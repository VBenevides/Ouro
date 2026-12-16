package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runsRoot(t *testing.T, count int) string {
	t.Helper()
	root := t.TempDir()
	for number := 1; number <= count; number++ {
		directory := filepath.Join(root, ".ouro", "runs", fmt.Sprintf("%03d-quality", number))
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestRunsGroupRejectsInvalidOptionsAndUnknownSubcommand(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{
		{"runs"},
		{"runs", "other"},
		{"runs", "group", "--root", root, "--size", "0"},
		{"runs", "group", "--root", root, "--keep", "-1"},
		{"runs", "group", "--root", root, "extra"},
	} {
		var out, errOut bytes.Buffer
		if code := Run(args, &out, &errOut); code != 2 {
			t.Fatalf("%v exit code = %d (%s)", args, code, errOut.String())
		}
	}
}

func TestRunsGroupDryRunListsMovesWithoutChangingFiles(t *testing.T) {
	root := runsRoot(t, 4)
	var out, errOut bytes.Buffer
	// Older directories are movable even without completion markers.
	if code := Run([]string{"runs", "group", "--root", root, "--size", "2", "--keep", "1", "--dry-run"}, &out, &errOut); code != 0 {
		t.Fatalf("exit code %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "would move .ouro/runs/001-quality -> .ouro/runs/runs-001_002/001-quality") {
		t.Fatalf("output: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".ouro/runs/001-quality")); err != nil {
		t.Fatal(err)
	}
}

func TestRunsGroupMovesCompleteRuns(t *testing.T) {
	root := runsRoot(t, 4)
	for number := 1; number <= 4; number++ {
		marker := filepath.Join(root, ".ouro", "runs", fmt.Sprintf("%03d-quality", number), ".complete")
		if err := os.WriteFile(marker, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	if code := Run([]string{"runs", "group", "--root", root, "--size", "2", "--keep", "1"}, &out, &errOut); code != 0 {
		t.Fatalf("exit code %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "move .ouro/runs/001-quality -> .ouro/runs/runs-001_002/001-quality") {
		t.Fatalf("output: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".ouro/runs/runs-001_002/002-quality/.complete")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := Run([]string{"runs", "group", "--root", root, "--size", "2", "--keep", "1"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "no runs to group") {
		t.Fatalf("repeated call: %d %s", code, out.String())
	}
}
