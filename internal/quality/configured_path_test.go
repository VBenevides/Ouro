package quality

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlannerResolvesConfiguredExecutablePaths(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	tool := filepath.Join(root, "tool dir", "scanner")
	if err := os.MkdirAll(filepath.Dir(tool), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	state := &plannerState{root: root, lookup: func(path string) (string, error) { return path, nil }}
	got, err := state.resolveExecutable("${ROOT}/tool dir/scanner", root)
	if err != nil || got != tool {
		t.Fatalf("ROOT executable = %q, %v; want %q", got, err, tool)
	}
	got, err = state.resolveExecutable("~/bin/scanner", root)
	if err != nil || got != filepath.Join(home, "bin", "scanner") {
		t.Fatalf("tilde executable = %q, %v", got, err)
	}
	if _, err := state.resolveExecutable("$TOOLS/scanner", root); err == nil || !strings.Contains(err.Error(), "unsupported form") {
		t.Fatalf("unsupported form was accepted: %v", err)
	}
}
