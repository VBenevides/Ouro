package gates

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/VBenevides/Ouro/internal/process"
)

// lockedRunner keeps parallel gate execution race free, because the shared
// inspectingRunner records one command without a lock.
type lockedRunner struct {
	mu      sync.Mutex
	command process.Command
}

func (r *lockedRunner) Run(_ context.Context, command process.Command) process.Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.command = command
	return process.Result{Status: process.StatusPass, ExitCode: 0}
}

// TestExecutorReusesSuppliedProjectSnapshot proves that one batch shares the
// caller snapshot, so Ouro walks the inputs once instead of once per gate.
func TestExecutorReusesSuppliedProjectSnapshot(t *testing.T) {
	root := t.TempDir()
	const supplied = "supplied-project-snapshot"
	results := (Executor{Runner: &lockedRunner{}, ProjectSnapshot: supplied}).Run(context.Background(), root, []Gate{
		{Name: "first", Command: []string{"true"}},
		{Name: "second", Command: []string{"true"}},
	}, true)
	if len(results) != 2 {
		t.Fatalf("result count = %d, want 2", len(results))
	}
	for _, result := range results {
		if result.Status != Pass {
			t.Fatalf("gate %q status = %s: %s", result.Name, result.Status, result.Detail)
		}
		if result.ProjectSnapshot != supplied {
			t.Fatalf("gate %q snapshot = %q, want %q", result.Name, result.ProjectSnapshot, supplied)
		}
		if result.InputHash == "" {
			t.Fatalf("gate %q has no input hash for the supplied snapshot", result.Name)
		}
	}
}

// TestExecutorHashesProjectInputsWhenSnapshotIsEmpty keeps the default path:
// a batch without a supplied snapshot hashes the project inputs itself.
func TestExecutorHashesProjectInputsWhenSnapshotIsEmpty(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "input.txt"), []byte("value"), 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := snapshotHash(root)
	if err != nil {
		t.Fatal(err)
	}
	results := (Executor{Runner: &inspectingRunner{}}).Run(context.Background(), root, []Gate{{Name: "only", Command: []string{"true"}}}, false)
	if results[0].Status != Pass || results[0].ProjectSnapshot != want {
		t.Fatalf("snapshot = %q, want %q (detail %s)", results[0].ProjectSnapshot, want, results[0].Detail)
	}
}
