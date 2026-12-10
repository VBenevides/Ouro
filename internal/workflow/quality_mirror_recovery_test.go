package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
)

func workflowScratchEntries(t *testing.T, scratch string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(scratch)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestQualityMirrorIsRemovedAfterNormalFailureAndCancelledRuns(t *testing.T) {
	for _, name := range []string{"normal", "failure", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			root, scratch := t.TempDir(), t.TempDir()
			cfg := config.Default(root)
			cfg.Quality.ScratchDir = scratch
			cfg.Quality.Fast.Commands = []config.GateConfig{{Name: "check", Command: []string{"check"}}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			options := QualityOptions{Root: root, RunID: name, Stage: "fast", Config: cfg, Runner: qualityPassRunner{}, Ephemeral: true}
			switch name {
			case "failure":
				options.Runner = qualityFailingTestRunner{}
				cfg.Quality.Fast.Commands = []config.GateConfig{{Name: "go-test", Command: []string{"go", "test"}}}
				options.Config = cfg
			case "cancelled":
				options.Runner = qualityMutatingRunner{cancel: cancel}
			}
			_, _ = RunQuality(ctx, options)
			if entries := workflowScratchEntries(t, scratch); len(entries) != 0 {
				t.Fatalf("scratch artifacts remain: %v", entries)
			}
		})
	}
}

func TestQualityRecoversAbandonedMirrorBeforeStartingAndReportsBytes(t *testing.T) {
	root, scratch := t.TempDir(), t.TempDir()
	if output, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, output)
	}
	abandoned := filepath.Join(scratch, "ouro-inputs-abandoned")
	if err := os.MkdirAll(abandoned, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(abandoned, "payload"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	owner, err := json.Marshal(map[string]any{"version": 1, "pid": ended.Process.Pid, "project": root, "mirror": "ouro-inputs-abandoned"})
	if err != nil {
		t.Fatal(err)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(root); resolveErr == nil {
		owner, _ = json.Marshal(map[string]any{"version": 1, "pid": ended.Process.Pid, "project": resolved, "mirror": "ouro-inputs-abandoned"})
	}
	if err := os.WriteFile(abandoned+".owner", owner, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default(root)
	cfg.Quality.ScratchDir = scratch
	var progress bytes.Buffer
	_, err = RunQuality(context.Background(), QualityOptions{Root: root, RunID: "recover", Stage: "fast", Config: cfg, Runner: qualityPassRunner{}, Progress: &progress, Ephemeral: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(progress.String(), "Recovered 1 abandoned quality input mirror(s), freed 5 bytes") {
		t.Fatalf("recovery report missing: %q", progress.String())
	}
	if entries := workflowScratchEntries(t, scratch); len(entries) != 0 {
		t.Fatalf("abandoned artifacts remain: %v", entries)
	}
}
