package workflow

import (
	"context"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
	ouroGit "github.com/VBenevides/Ouro/internal/git"
)

// TestRunQualitySharesOneSnapshotPerGateBatch checks that every gate in a stage
// records the same project snapshot, and that the snapshot matches the inputs.
func TestRunQualitySharesOneSnapshotPerGateBatch(t *testing.T) {
	root := t.TempDir()
	required := false
	result, err := RunQuality(context.Background(), QualityOptions{
		Root: root, RunID: "snapshot", Stage: "fast", Ephemeral: true, Runner: qualityPassRunner{},
		Config: config.Config{Quality: config.QualityConfig{Fast: config.GateList{Commands: []config.GateConfig{
			{Name: "first", Command: []string{"first"}, Required: &required},
			{Name: "second", Command: []string{"second"}, Required: &required},
		}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want, err := ouroGit.SnapshotQualityInputs(root)
	if err != nil {
		t.Fatal(err)
	}
	recorded := 0
	for _, gate := range result.Results {
		if gate.Name != "first" && gate.Name != "second" {
			continue
		}
		recorded++
		if gate.ProjectSnapshot != want.Hash {
			t.Fatalf("gate %q snapshot = %q, want project snapshot %q", gate.Name, gate.ProjectSnapshot, want.Hash)
		}
	}
	if recorded != 2 {
		t.Fatalf("recorded %d gate results, want 2: %+v", recorded, result.Results)
	}
}
