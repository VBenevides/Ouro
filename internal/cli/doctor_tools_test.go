package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
)

// installManagedTool writes an executable into the Ouro home tools directory.
func installManagedTool(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(os.Getenv("OURO_HOME"), "tools")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestToolsFindsManagedTool proves that `ouro tools` searches the Ouro tools
// directory when PATH does not contain the executable.
func TestToolsFindsManagedTool(t *testing.T) {
	withMachine(t, nil, nil)
	want := installManagedTool(t, "sonar-scanner")
	var out bytes.Buffer
	if code := runTools([]string{"sonar-scanner"}, &out, &out); code != 0 {
		t.Fatalf("exit code = %d: %s", code, out.String())
	}
	if !strings.Contains(out.String(), "sonar-scanner: "+want) {
		t.Fatalf("output = %q, want the managed path %q", out.String(), want)
	}
}

// TestDoctorFindsManagedTool proves that `ouro doctor` resolves gate commands
// that only exist in the Ouro tools directory.
func TestDoctorFindsManagedTool(t *testing.T) {
	withMachine(t, nil, nil)
	installManagedTool(t, "sonar-scanner")
	root := t.TempDir()
	cfg := config.Default(root)
	cfg.Quality.Fast = config.GateList{Commands: []config.GateConfig{{Name: "probe", Command: []string{"sonar-scanner"}}}}
	cfg.Quality.Complete = config.GateList{}
	if err := os.MkdirAll(filepath.Join(root, ".ouro"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Write(filepath.Join(root, ".ouro", "config.yaml"), cfg); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	runDoctor([]string{"--root", root, "--json"}, &out, &out)
	var payload struct {
		Checks []doctorCheck `json:"checks"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("doctor output is not JSON: %v\n%s", err, out.String())
	}
	for _, check := range payload.Checks {
		if check.Name != "tool:sonar-scanner" {
			continue
		}
		if !check.Ready {
			t.Fatalf("tool check = %+v, want ready", check)
		}
		return
	}
	t.Fatalf("doctor reported no tool:sonar-scanner check: %s", out.String())
}
