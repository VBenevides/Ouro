package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
	"github.com/VBenevides/Ouro/internal/quality"
)

func TestQualityRequiredOmissionBlocksJSONAndExit(t *testing.T) {
	root := t.TempDir()
	if err := config.Init(root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app.py"), []byte("value = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "requirements.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, path, err := config.LoadFromRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	overrides := map[string]config.CommandOverride{}
	for _, name := range []string{"python-format", "python-ruff", "python-typecheck"} {
		overrides[name] = config.CommandOverride{Command: []string{"true"}}
	}
	required := true
	cfg.Languages = map[string]config.LanguageConfig{"python": {Overrides: overrides, Gates: map[string]config.GatePolicy{"python-test": {Required: &required}}}}
	if err := config.Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	code := Run([]string{"quality", "--root", root, "--stage", "fast", "--json"}, &out, &stderr)
	var result quality.CommandResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("%v: %s stderr=%s", err, out.String(), stderr.String())
	}
	if code != 1 || result.Status != quality.StatusBlocked || result.Result.Status != quality.StatusBlocked {
		t.Fatalf("code=%d result=%+v stderr=%s", code, result, stderr.String())
	}
	if !strings.Contains(result.Summary, "python-test") || !strings.Contains(result.Summary, "NOT_RUN") || !strings.Contains(result.Summary, "No test suite") {
		t.Fatal(result.Summary)
	}
}
