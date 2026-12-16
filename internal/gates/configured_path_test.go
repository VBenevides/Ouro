package gates

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
	"github.com/VBenevides/Ouro/internal/process"
)

type recordingPathRunner struct{ commands []process.Command }

func (r *recordingPathRunner) Run(_ context.Context, command process.Command) process.Result {
	r.commands = append(r.commands, command)
	return process.Result{Status: process.StatusPass, ExitCode: 0}
}

func configuredPathGate(command ...string) Gate {
	return Gate{Name: "audit", Level: "fast", Category: "security", Command: command}
}

func runConfiguredPathGate(t *testing.T, gate Gate, root, mirror string, runner process.Runner) Result {
	t.Helper()
	results := Executor{Runner: runner, WorkRoot: mirror}.Run(context.Background(), root, []Gate{gate}, false)
	if len(results) != 1 {
		t.Fatalf("unexpected results: %+v", results)
	}
	return results[0]
}

func TestGateExecutableAndAuditFileExpandInsideMirror(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	source, mirror := t.TempDir(), filepath.Join(t.TempDir(), "mirror dir")
	if err := os.MkdirAll(mirror, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		command []string
		want    []string
	}{
		{"tilde executable", []string{"~/bin/tool", "check"}, []string{filepath.Join(home, "bin/tool"), "check"}},
		{"HOME executable", []string{"$HOME/bin/tool", "check"}, []string{filepath.Join(home, "bin/tool"), "check"}},
		{"ROOT file stays in mirror", []string{"cargo", "audit", "--no-fetch", "--db", "db", "--file", "${ROOT}/Cargo.lock"}, []string{"cargo", "audit", "--no-fetch", "--db", "db", "--file", mirror + "/Cargo.lock"}},
		{"ROOT file equals form", []string{"cargo", "audit", "--no-fetch", "--db", "db", "--file=${ROOT}/my lock/Cargo.lock"}, []string{"cargo", "audit", "--no-fetch", "--db", "db", "--file=" + mirror + "/my lock/Cargo.lock"}},
		{"relative file unchanged", []string{"cargo", "audit", "--no-fetch", "--db", "db", "--file", "sub/Cargo.lock"}, []string{"cargo", "audit", "--no-fetch", "--db", "db", "--file", "sub/Cargo.lock"}},
		{"absolute file unchanged", []string{"cargo", "audit", "--no-fetch", "--db", "db", "--file", "/abs/Cargo.lock"}, []string{"cargo", "audit", "--no-fetch", "--db", "db", "--file", "/abs/Cargo.lock"}},
		{"other command keeps ROOT text", []string{"echo", "${ROOT}/x"}, []string{"echo", "${ROOT}/x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &recordingPathRunner{}
			result := runConfiguredPathGate(t, configuredPathGate(tc.command...), source, mirror, runner)
			if result.Status != Pass || len(runner.commands) != 1 {
				t.Fatalf("unexpected result: %+v commands=%d", result, len(runner.commands))
			}
			got := append([]string{runner.commands[0].Executable}, runner.commands[0].Args...)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("command = %q; want %q", got, tc.want)
			}
			for _, argument := range got {
				if strings.Contains(argument, source) {
					t.Fatalf("source root leaked into mirror run: %q", got)
				}
			}
		})
	}
}

func TestGateUnsupportedAndUnsetPathFormsFailBeforeStart(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	for _, tc := range []struct {
		name    string
		command []string
		want    string
	}{
		{"unset HOME", []string{"$HOME/bin/tool", "check"}, "home directory is not set"},
		{"unsupported variable", []string{"$TOOLS/cargo"}, "unsupported form"},
		{"unsupported audit file", []string{"cargo", "audit", "--no-fetch", "--db", "db", "--file", "$LOCK"}, "unsupported form"},
		{"unsupported audit file equals", []string{"cargo", "audit", "--no-fetch", "--db", "db", "--file=~other/Cargo.lock"}, "unsupported form"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &recordingPathRunner{}
			result := runConfiguredPathGate(t, configuredPathGate(tc.command...), t.TempDir(), "", runner)
			if result.Status != Error || !strings.Contains(result.Detail, tc.want) || len(runner.commands) != 0 {
				t.Fatalf("unexpected result: %+v commands=%d", result, len(runner.commands))
			}
		})
	}
}

func TestGateMissingToolAndUnreadableToolHaveDistinctDiagnostics(t *testing.T) {
	root := t.TempDir()
	missing := runConfiguredPathGate(t, configuredPathGate("${ROOT}/missing-tool"), root, root, process.OSRunner{})
	if missing.Status != Skipped || !strings.Contains(missing.Detail, "gate executable unavailable") {
		t.Fatalf("missing tool result: %+v", missing)
	}
	unreadable := filepath.Join(root, "unreadable-tool")
	if err := os.WriteFile(unreadable, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	denied := runConfiguredPathGate(t, configuredPathGate("${ROOT}/unreadable-tool"), root, root, process.OSRunner{})
	if denied.Status != Error || !strings.Contains(denied.Detail, "permission denied") || strings.Contains(denied.Detail, "gate executable unavailable") {
		t.Fatalf("unreadable tool result: %+v", denied)
	}
}

func TestScannerExecutablesExpandAndRejectUnsupportedForms(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	if _, err := RunSonar(context.Background(), root, sonarPathConfig("$TOOLS/sonar-scanner"), &recordingPathRunner{}, nil); err == nil || !strings.Contains(err.Error(), "unsupported form") {
		t.Fatalf("Sonar executable was not rejected: %v", err)
	}
	outcome, err := RunCodeQL(context.Background(), root, codeQLPathConfig("$TOOLS/codeql"), &recordingPathRunner{})
	if err != nil || outcome.Result.Status != Error || !strings.Contains(outcome.Result.Detail, "unsupported form") {
		t.Fatalf("CodeQL executable was not rejected: %+v, %v", outcome, err)
	}
	runner := &recordingPathRunner{}
	_, _ = RunCodeQL(context.Background(), root, codeQLPathConfig("~/bin/codeql"), runner)
	if len(runner.commands) == 0 || runner.commands[0].Executable != filepath.Join(root, "bin/codeql") {
		t.Fatalf("CodeQL tilde was not expanded: %+v", runner.commands)
	}
}

func sonarPathConfig(executable string) config.SonarConfig {
	return config.SonarConfig{Mode: "managed-local", URL: "http://localhost:9000", ProjectKey: "ouro", Executable: executable}
}

func codeQLPathConfig(executable string) config.CodeQLConfig {
	return config.CodeQLConfig{Language: "go", Executable: executable}
}
