package provision

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/process"
)

type fake struct {
	commands []string
	cancel   context.CancelFunc
	cancelOn string
}

func (f *fake) Run(_ context.Context, command process.Command) process.Result {
	line := command.Executable + " " + strings.Join(command.Args, " ")
	f.commands = append(f.commands, line)
	if f.cancel != nil && strings.Contains(line, f.cancelOn) {
		f.cancel()
		return process.Result{Status: process.StatusCancelled, Err: "process cancelled"}
	}
	if gobin := command.Environment["GOBIN"]; gobin != "" {
		_ = os.WriteFile(filepath.Join(gobin, "govulncheck"), []byte("x"), 0o755)
	}
	return process.Result{Status: process.StatusPass}
}

func TestInstallPinsVersionAndPlacesBinaryInOuroDirectory(t *testing.T) {
	root := t.TempDir()
	spec, _ := Lookup("govulncheck")
	runner := &fake{}
	if err := (Installer{Root: root, Runner: runner}).Install(context.Background(), []Spec{spec}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runner.commands[0], "govulncheck@"+spec.Version) {
		t.Errorf("version not pinned: %v", runner.commands)
	}
	if _, err := os.Stat(filepath.Join(BinDir(root), "govulncheck")); err != nil {
		t.Fatal(err)
	}
}

func TestInstallRejectsHashMismatch(t *testing.T) {
	root := t.TempDir()
	spec, _ := Lookup("govulncheck")
	spec.SHA256 = strings.Repeat("0", 64)
	err := (Installer{Root: root, Runner: &fake{}}).Install(context.Background(), []Spec{spec})
	if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(BinDir(root), "govulncheck")); statErr == nil {
		t.Error("a binary with a wrong hash was installed")
	}
}

func TestCancelledInstallLeavesNoPartialTool(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	spec, _ := Lookup("govulncheck")
	err := (Installer{Root: root, Runner: &fake{cancel: cancel, cancelOn: "go install"}}).Install(ctx, []Spec{spec})
	if err == nil || !strings.Contains(err.Error(), "cancel") {
		t.Fatalf("err = %v", err)
	}
	var left []string
	_ = filepath.Walk(ToolsDir(root), func(path string, info os.FileInfo, _ error) error {
		if info != nil && !info.IsDir() {
			left = append(left, path)
		}
		return nil
	})
	if len(left) != 0 {
		t.Errorf("partial files: %v", left)
	}
	if staging, _ := filepath.Glob(filepath.Join(ToolsDir(root), ".staging-*")); len(staging) != 0 {
		t.Errorf("staging left: %v", staging)
	}
}

func TestPipInstallFailureRemovesVirtualEnvironment(t *testing.T) {
	root := t.TempDir()
	spec, _ := Lookup("ruff")
	runner := &fake{cancel: func() {}, cancelOn: "pip install"}
	_ = (Installer{Root: root, Runner: runner}).Install(context.Background(), []Spec{spec})
	if _, err := os.Stat(filepath.Join(ToolsDir(root), "venvs", "ruff")); err == nil {
		t.Error("virtual environment left after failure")
	}
}

func TestUnknownToolIsNotInstalled(t *testing.T) {
	err := (Installer{Root: t.TempDir()}).Install(context.Background(), []Spec{{Tool: "codeql"}})
	if err == nil || !strings.Contains(err.Error(), "does not install") {
		t.Fatalf("err = %v", err)
	}
}

func TestRequiredToolchainMissingGivesGuidance(t *testing.T) {
	spec, _ := Lookup("govulncheck")
	err := (Installer{Root: t.TempDir(), Lookup: func(string) (string, error) { return "", os.ErrNotExist }}).Install(context.Background(), []Spec{spec})
	if err == nil || !strings.Contains(err.Error(), "toolchain") {
		t.Fatalf("err = %v", err)
	}
}
