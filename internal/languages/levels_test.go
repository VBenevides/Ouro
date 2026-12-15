package languages

import (
	"sort"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
)

var gateSets = map[string]struct{ fast, complete []string }{
	"go":         {[]string{"go-format", "go-vet", "go-test", "go-lint", "go-race"}, []string{"go-vulncheck", "go-mutation"}},
	"rust":       {[]string{"rust-format", "rust-check", "rust-clippy", "rust-test"}, []string{"rust-dependency-audit", "rust-mutation"}},
	"python":     {[]string{"python-format", "python-ruff", "python-typecheck", "python-test"}, []string{"python-dependency-audit", "python-mutation"}},
	"javascript": {[]string{"javascript-format", "javascript-lint", "javascript-test"}, []string{"javascript-dependency-audit", "javascript-mutation"}},
	"csharp":     {[]string{"csharp-format", "csharp-build", "csharp-test"}, []string{"csharp-dependency-audit", "csharp-mutation"}},
	"java":       {[]string{"java-format", "java-build", "java-checkstyle", "java-pmd", "java-spotbugs", "java-test"}, []string{"java-dependency-audit", "java-mutation"}},
	"c":          {[]string{"c-format", "c-lint", "c-tidy", "c-test"}, nil},
	"cpp":        {[]string{"cpp-format", "cpp-lint", "cpp-tidy", "cpp-test"}, nil},
}

func levelNames(language, level string) []string {
	root := "/project"
	d := Detection{Language: language, Root: root, Supported: true, Evidence: []Evidence{{Kind: "source", Path: "a.c"}}}
	names := []string{}
	for _, gate := range profile(root, d, level) {
		names = append(names, gate.Name+"@"+gate.Level)
	}
	sort.Strings(names)
	return names
}

func TestGateSetsAreStableByLanguageAndLevel(t *testing.T) {
	for language, want := range gateSets {
		got := strings.Join(levelNames(language, "complete"), ",")
		var expected []string
		for _, name := range want.fast {
			expected = append(expected, name+"@fast")
		}
		for _, name := range want.complete {
			expected = append(expected, name+"@complete")
		}
		sort.Strings(expected)
		if got != strings.Join(expected, ",") {
			t.Errorf("%s gates\n got %s\nwant %s", language, got, strings.Join(expected, ","))
		}
	}
}

func TestEveryGateBelongsToOneLevelAndFastHoldsNoMutation(t *testing.T) {
	for language := range gateSets {
		seen := map[string]string{}
		for _, entry := range levelNames(language, "complete") {
			name, level, _ := strings.Cut(entry, "@")
			if previous, ok := seen[name]; ok && previous != level {
				t.Errorf("%s is in %s and %s", name, previous, level)
			}
			seen[name] = level
			if strings.HasSuffix(name, "-mutation") && level != "complete" {
				t.Errorf("mutation gate %s is in %s", name, level)
			}
		}
		for _, entry := range levelNames(language, "fast") {
			if strings.Contains(entry, "-mutation") || strings.HasSuffix(entry, "@complete") {
				t.Errorf("%s fast profile holds %s", language, entry)
			}
		}
	}
}

func TestRaceGateRunsInFastOnlyWhereARaceToolExists(t *testing.T) {
	if !strings.Contains(strings.Join(levelNames("go", "fast"), ","), "go-race@fast") {
		t.Error("go-race is not in the fast level")
	}
	for _, language := range []string{"rust", "python", "javascript", "java", "csharp", "c", "cpp"} {
		for _, entry := range levelNames(language, "complete") {
			if strings.Contains(entry, "race") {
				t.Errorf("%s has a race gate: %s", language, entry)
			}
		}
	}
}

func TestRaceGateNeedsTestsAndMutationStaysAdvisoryWithoutTests(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default(root)
	cfg.Languages = map[string]config.LanguageConfig{"go": {Mode: "enabled", Level: "complete"}}
	withoutTests := Detection{Language: "go", Root: root, Supported: true, Tools: []string{"gremlins"}, Evidence: []Evidence{{Kind: "source", Path: "a.go"}}}
	candidates, err := Resolve(root, cfg, []Detection{withoutTests})
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range candidates {
		switch candidate.Gate.Name {
		case "go-race", "go-test":
			if candidate.Applicable || !strings.Contains(candidate.Reason, "No test suite") {
				t.Errorf("%s applicable without tests: %+v", candidate.Gate.Name, candidate)
			}
		case "go-mutation":
			if !candidate.Applicable || candidate.Gate.Required {
				t.Errorf("go-mutation must run as advisory so a failure warns: %+v", candidate)
			}
		}
	}
}

func TestGoMutationAdvisoryAndConfigDriven(t *testing.T) {
	root := t.TempDir()
	writeLanguageFixture(t, root, map[string]string{"go.mod": "module x\n", "a.go": "package x\n", "a_test.go": "package x\n", ".gremlins.yaml": "unleash: {}\n"})
	detections, err := Detect(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default(root)
	cfg.Languages = map[string]config.LanguageConfig{"go": {Mode: "enabled", Level: "complete"}}
	candidates, err := Resolve(root, cfg, detections)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range candidates {
		if candidate.Gate.Name == "go-mutation" && (!candidate.Applicable || candidate.Gate.Required) {
			t.Fatalf("go-mutation must be applicable and advisory: %+v", candidate)
		}
		if candidate.Gate.Name == "go-race" && (!candidate.Applicable || !candidate.Gate.Required) {
			t.Fatalf("go-race must be a required fast gate: %+v", candidate)
		}
	}
}
