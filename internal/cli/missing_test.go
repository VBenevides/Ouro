package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
	"github.com/VBenevides/Ouro/internal/process"
	"github.com/VBenevides/Ouro/internal/provision"
)

type installRecorder struct {
	commands []string
	failOn   string
	cancel   context.CancelFunc
	onGoBin  func(dir string)
}

func (r *installRecorder) Run(_ context.Context, command process.Command) process.Result {
	line := command.Executable + " " + strings.Join(command.Args, " ")
	r.commands = append(r.commands, line)
	if r.cancel != nil {
		r.cancel()
	}
	if r.failOn != "" && strings.Contains(line, r.failOn) {
		return process.Result{Status: process.StatusFail, ExitCode: 1, Err: "network unreachable"}
	}
	if gobin := command.Environment["GOBIN"]; gobin != "" && strings.HasPrefix(line, "go install") {
		_ = os.WriteFile(filepath.Join(gobin, filepath.Base(strings.Split(strings.Fields(line)[2], "@")[0])), []byte("binary"), 0o755)
	}
	return process.Result{Status: process.StatusPass}
}

type versionProbe struct{}

func (versionProbe) Run(context.Context, process.Command) process.Result {
	return process.Result{Status: process.StatusPass, Stdout: []byte("tool 1.0\n")}
}

func missingProject(t *testing.T, gates []config.GateConfig) string {
	t.Helper()
	dir := t.TempDir()
	if err := config.Init(dir); err != nil {
		t.Fatal(err)
	}
	cfg, path, err := config.LoadFromRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Quality.Fast.Commands = gates
	if err := config.Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	return dir
}

func lookupOnly(found ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		for _, entry := range found {
			if entry == name {
				return "/usr/bin/" + name, nil
			}
		}
		// Like exec.LookPath, find tools that Ouro installed on the managed PATH.
		for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
			if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
				return filepath.Join(dir, name), nil
			}
		}
		return "", errors.New("not found")
	}
}

// withMachine isolates PATH so the developer's own tools never count as installed.
// The test PATH holds only a symlink to `true`, which some tests run as a gate.
func withMachine(t *testing.T, lookup func(string) (string, error), runner process.Runner) {
	t.Helper()
	isolated := t.TempDir()
	if truePath, err := exec.LookPath("true"); err == nil {
		_ = os.Symlink(truePath, filepath.Join(isolated, "true"))
	}
	t.Setenv("PATH", isolated)
	t.Setenv("OURO_HOME", t.TempDir())
	oldLookup, oldRunner, oldProbe, oldClient, oldSpec := qualityLookup, installRunner, probeRunner, installClient, lookupSpec
	qualityLookup, installRunner, probeRunner = lookup, runner, versionProbe{}
	t.Cleanup(func() {
		qualityLookup, installRunner, probeRunner, installClient, lookupSpec = oldLookup, oldRunner, oldProbe, oldClient, oldSpec
	})
}

// serveTool replaces the golangci-lint archive with one from a local HTTPS server.
// It returns the number of downloads and a function that corrupts the archive.
func serveTool(t *testing.T, status int) (*int, func()) {
	t.Helper()
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(gz)
	_ = writer.WriteHeader(&tar.Header{Name: "golangci-lint-x/golangci-lint", Mode: 0o755, Size: 2, Typeflag: tar.TypeReg})
	_, _ = writer.Write([]byte("#!"))
	_ = writer.Close()
	_ = gz.Close()
	body := buffer.Bytes()
	sum := sha256.Sum256(body)
	downloads := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		downloads++
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	installClient = server.Client()
	lookupSpec = func(name string) (provision.Spec, bool) {
		spec, ok := provision.Lookup(name)
		if ok && name == "golangci-lint" {
			spec.Assets = []provision.Asset{{OS: runtime.GOOS, Arch: runtime.GOARCH, URL: server.URL + "/g.tar.gz", SHA256: hex.EncodeToString(sum[:])}}
		}
		return spec, ok
	}
	return &downloads, func() { body[len(body)-1] ^= 0xff }
}

func runQualityArgs(dir string, extra ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	args := append([]string{"quality", "--root", dir, "--stage", "fast"}, extra...)
	return Run(args, &out, &errOut), out.String(), errOut.String()
}

func TestMissingToolExitsTenAndNamesBothFlags(t *testing.T) {
	dir := missingProject(t, []config.GateConfig{{Name: "custom", Command: []string{"absent-tool"}}})
	withMachine(t, lookupOnly(), nil)
	code, out, errOut := runQualityArgs(dir)
	if code != 10 {
		t.Fatalf("exit code = %d, want 10: out=%q err=%q", code, out, errOut)
	}
	for _, want := range []string{"absent-tool", "--skip-missing", "--install-missing"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("message lacks %q: %s", want, errOut)
		}
	}
	if strings.Contains(out, "Quality:") {
		t.Errorf("a gate ran before the exit: %s", out)
	}
}

func TestNoMissingToolKeepsNormalExitAndOutput(t *testing.T) {
	dir := missingProject(t, []config.GateConfig{{Name: "custom", Command: []string{"true"}}})
	code, out, errOut := runQualityArgs(dir)
	if code != 0 || errOut != "" || !strings.Contains(out, "Quality: PASS") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestSkipAndInstallTogetherAreUsageError(t *testing.T) {
	dir := missingProject(t, nil)
	code, _, errOut := runQualityArgs(dir, "--skip-missing", "--install-missing")
	if code != 2 || !strings.Contains(errOut, "cannot be used together") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestSkipMissingRunsOtherGatesAndKeepsRequiredBlocked(t *testing.T) {
	required := true
	dir := missingProject(t, []config.GateConfig{{Name: "present", Command: []string{"true"}}, {Name: "absent", Command: []string{"absent-tool"}, Required: &required}})
	withMachine(t, nil, nil)
	code, out, _ := runQualityArgs(dir, "--skip-missing")
	if code != 1 || !strings.Contains(out, "Quality: BLOCKED") || !strings.Contains(out, "present: PASS") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestPlanAndItemListNeverInstallAndReportMissing(t *testing.T) {
	dir := missingProject(t, []config.GateConfig{{Name: "custom", Command: []string{"absent-tool"}}})
	recorder := &installRecorder{}
	withMachine(t, lookupOnly(), recorder)
	for _, extra := range [][]string{{"--plan", "--install-missing"}, {"--item", "--install-missing"}} {
		if code, _, errOut := runQualityArgs(dir, extra...); code != 2 || !strings.Contains(errOut, "never install") {
			t.Errorf("%v: code=%d err=%q", extra, code, errOut)
		}
	}
	code, out, _ := runQualityArgs(dir, "--plan")
	if code != 1 || !strings.Contains(out, "absent-tool") {
		t.Errorf("--plan code=%d out=%q", code, out)
	}
	if len(recorder.commands) != 0 {
		t.Errorf("plan installed: %v", recorder.commands)
	}
}

func goProject(t *testing.T) string {
	t.Helper()
	dir := missingProject(t, nil)
	cfg, path, err := config.LoadFromRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Languages = map[string]config.LanguageConfig{"go": {Mode: "enabled", Level: "fast"}}
	if err := config.Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"go.mod": "module x\n\ngo 1.22\n", "a.go": "package x\n", "a_test.go": "package x\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestInstallMissingInstallsOnlyDetectedLanguageToolsAndIsRepeatable(t *testing.T) {
	dir := goProject(t)
	recorder := &installRecorder{}
	withMachine(t, lookupOnly("go", "gofmt", "python3"), recorder)
	downloads, _ := serveTool(t, 200)
	code, _, errOut := runQualityArgs(dir, "--install-missing")
	if *downloads != 1 {
		t.Fatalf("golangci-lint not installed: code=%d downloads=%d err=%q", code, *downloads, errOut)
	}
	for _, line := range recorder.commands {
		for _, other := range []string{"ruff", "pip-audit", "mutmut"} {
			if strings.Contains(line, other) {
				t.Errorf("installed a tool for an undetected language: %s", line)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(provision.ToolsDir(provision.HomeDir()), "golangci-lint")); err != nil {
		t.Errorf("tool missing from the Ouro tool directory: %v", err)
	}
	withMachine(t, lookupOnly("go", "gofmt", "python3", "golangci-lint"), recorder)
	again, _ := serveTool(t, 200)
	runQualityArgs(dir, "--install-missing")
	if *again != 0 {
		t.Errorf("second run downloaded again: %d", *again)
	}
}

func TestInstallMissingFailureStopsBeforeGates(t *testing.T) {
	dir := goProject(t)
	withMachine(t, lookupOnly("go", "gofmt"), &installRecorder{})
	serveTool(t, 503)
	code, out, errOut := runQualityArgs(dir, "--install-missing")
	if code != 1 || !strings.Contains(errOut, "HTTP 503") || !strings.Contains(errOut, "No gate ran") || strings.Contains(out, "Quality:") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	entries, _ := os.ReadDir(provision.ToolsDir(provision.HomeDir()))
	if len(entries) != 0 {
		t.Errorf("failed install left files: %v", entries)
	}
}

func TestInstallMissingRejectsTamperedArchive(t *testing.T) {
	dir := goProject(t)
	withMachine(t, lookupOnly("go", "gofmt"), &installRecorder{})
	_, corrupt := serveTool(t, 200)
	corrupt()
	code, out, errOut := runQualityArgs(dir, "--install-missing")
	if code != 1 || !strings.Contains(errOut, "hash mismatch") || strings.Contains(out, "Quality:") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(provision.ToolsDir(provision.HomeDir()), "golangci-lint")); err == nil {
		t.Error("a tampered binary was installed")
	}
}

func TestToolsInstalledInHomeAreFoundByLaterRunsWithoutInstalling(t *testing.T) {
	dir := goProject(t)
	withMachine(t, lookupOnly("go", "gofmt"), &installRecorder{})
	downloads, _ := serveTool(t, 200)
	if code, _, errOut := runQualityArgs(dir, "--install-missing"); *downloads != 1 {
		t.Fatalf("first install: code=%d downloads=%d err=%q", code, *downloads, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, ".ouro", "tools")); err == nil {
		t.Error("tool went into the project although home was writable")
	}
	other := goProject(t)
	again, _ := serveTool(t, 200)
	code, _, errOut := runQualityArgs(other, "--install-missing")
	if *again != 0 {
		t.Errorf("second project downloaded again: code=%d err=%q", code, errOut)
	}
}

func TestUseManagedToolsKeepsCallerPathFirst(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OURO_HOME", home)
	bin := provision.ToolsDir(home)
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/first:/second")
	useManagedTools(t.TempDir())
	if got := os.Getenv("PATH"); got != "/first:/second"+string(os.PathListSeparator)+bin {
		t.Errorf("PATH = %q", got)
	}
	useManagedTools(t.TempDir())
	if strings.Count(os.Getenv("PATH"), bin) != 1 {
		t.Errorf("directory added twice: %q", os.Getenv("PATH"))
	}
}

func TestCodeQLAndSonarAreNeverInstalled(t *testing.T) {
	dir := missingProject(t, nil)
	cfg, path, err := config.LoadFromRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Quality.CodeQL = config.CodeQLConfig{Enabled: true, Language: "go", Executable: "codeql-absent", Timeout: "1m"}
	if err := config.Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	recorder := &installRecorder{}
	withMachine(t, lookupOnly(), recorder)
	code, _, errOut := runQualityArgs(dir, "--stage", "complete", "--install-missing")
	if code != 10 || !strings.Contains(errOut, "never installs it") || len(recorder.commands) != 0 {
		t.Fatalf("code=%d err=%q cmds=%v", code, errOut, recorder.commands)
	}
}

func TestExitTenIsDocumented(t *testing.T) {
	for _, name := range []string{"../../README.md", "../../skills/ouro-quality/SKILL.md"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if !strings.Contains(text, "exit code 10") || !strings.Contains(text, "--install-missing") || !strings.Contains(text, "--skip-missing") {
			t.Errorf("%s does not document exit code 10 and both flags", name)
		}
	}
}
