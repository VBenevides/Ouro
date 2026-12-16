package languages

import (
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
)

func rustGates(t *testing.T, root string, detections []Detection) (map[string]bool, []string) {
	t.Helper()
	cfg := config.Default(root)
	cfg.Languages = map[string]config.LanguageConfig{"rust": {Mode: "enabled", Level: "fast"}}
	candidates, err := Resolve(root, cfg, detections)
	if err != nil {
		t.Fatal(err)
	}
	applicable := map[string]bool{}
	for _, candidate := range candidates {
		if candidate.Applicable && !candidate.Disabled {
			applicable[candidate.Gate.Name] = true
		}
	}
	return applicable, nil
}

// TestRustInlineTestsSatisfyTestEvidence covers the common crate layout, where
// unit tests live in source files and no tests/ directory exists.
func TestRustInlineTestsSatisfyTestEvidence(t *testing.T) {
	root, detections := detectFixture(t, map[string]string{
		"Cargo.toml": "[package]\nname = \"inline\"\n",
		"src/lib.rs": "pub fn double(value: i32) -> i32 {\n\tvalue * 2\n}\n\n#[cfg(test)]\nmod tests {\n\t#[test]\n\tfn doubles() {\n\t\tassert_eq!(double(2), 4);\n\t}\n}\n",
	})
	detection := findDetection(detections, "rust")
	if detection == nil {
		t.Fatal("rust was not detected")
	}
	found := false
	for _, evidence := range detection.Evidence {
		if evidence.Kind == "test" && evidence.Path == "src/lib.rs" {
			found = true
		}
	}
	if !found {
		t.Fatalf("source-file tests were not recorded as evidence: %+v", detection.Evidence)
	}
	applicable, _ := rustGates(t, root, detections)
	if !applicable["rust-test"] {
		t.Fatalf("rust-test is not applicable for a crate with inline tests: %v", applicable)
	}
}

// TestRustCrateWithoutTestsKeepsTestGateOut keeps the evidence rule for a crate
// that declares no test attribute.
func TestRustCrateWithoutTestsKeepsTestGateOut(t *testing.T) {
	root, detections := detectFixture(t, map[string]string{
		"Cargo.toml": "[package]\nname = \"plain\"\n",
		"src/lib.rs": "pub fn double(value: i32) -> i32 {\n\tvalue * 2\n}\n",
	})
	detection := findDetection(detections, "rust")
	if detection == nil {
		t.Fatal("rust was not detected")
	}
	for _, evidence := range detection.Evidence {
		if evidence.Kind == "test" {
			t.Fatalf("unexpected test evidence: %+v", evidence)
		}
	}
	applicable, _ := rustGates(t, root, detections)
	if applicable["rust-test"] {
		t.Fatalf("rust-test is applicable without test evidence: %v", applicable)
	}
}
