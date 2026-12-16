package quality

import (
	"context"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
)

func TestCodeQLLanguageNames(t *testing.T) {
	for _, test := range []struct {
		profile string
		want    string
		support bool
	}{
		{profile: "go", want: "go", support: true},
		{profile: "python", want: "python", support: true},
		{profile: "javascript", want: "javascript", support: true},
		{profile: "typescript", want: "javascript", support: true},
		{profile: "java", want: "java", support: true},
		{profile: "csharp", want: "csharp", support: true},
		{profile: "c", want: "cpp", support: true},
		{profile: "cpp", want: "cpp", support: true},
		{profile: "rust", want: "rust", support: true},
		{profile: "ruby", want: "", support: false},
		{profile: "kotlin", want: "", support: false},
		{profile: "unknown", want: "", support: false},
	} {
		name, ok := CodeQLLanguageName(test.profile)
		if ok != test.support || name != test.want {
			t.Fatalf("%s: name=%q ok=%t, want %q support=%t", test.profile, name, ok, test.want, test.support)
		}
	}
}

func TestCodeQLConfiguredAliasesMatchDetections(t *testing.T) {
	for _, test := range []struct {
		configured string
		files      map[string]string
	}{
		{configured: "c-cpp", files: map[string]string{"CMakeLists.txt": "project(example)\n", "lib.cpp": "int value() { return 1; }\n"}},
		{configured: "java-kotlin", files: map[string]string{
			"pom.xml":                    "<project/>\n",
			"src/main/java/App.java":     "class App {}\n",
			"src/main/java/Helper.java":  "class Helper {}\n",
			"src/test/java/AppTest.java": "class AppTest {}\n",
		}},
		{configured: "javascript-typescript", files: map[string]string{
			"package.json":  "{\"name\":\"example\",\"scripts\":{\"test\":\"node --test\"}}",
			"index.js":      "module.exports = 1;\n",
			"index.test.js": "test('value', () => {});\n",
		}},
	} {
		t.Run(test.configured, func(t *testing.T) {
			root := t.TempDir()
			writePlanFixture(t, root, test.files)
			cfg := config.Default(root)
			cfg.Quality.CodeQL = config.CodeQLConfig{Enabled: true, Language: test.configured, Executable: "./scripts/codeql"}
			plan, err := BuildPlan(context.Background(), PlanOptions{Root: root, Config: cfg, Profile: "complete", Runner: &versionRunner{}, LookupExecutable: foundExecutable})
			if err != nil {
				t.Fatal(err)
			}
			for _, gap := range plan.CoverageGaps {
				if gap.Code == "unsupported-codeql-language" || gap.Code == "codeql-language-unmatched" {
					t.Fatalf("configured %q produced gap %q: %s", test.configured, gap.Code, gap.Reason)
				}
			}
		})
	}
}

// TestCodeQLUnmatchedLanguageKeepsGap keeps the warning for a real mismatch.
func TestCodeQLUnmatchedLanguageKeepsGap(t *testing.T) {
	root := t.TempDir()
	writePlanFixture(t, root, map[string]string{"go.mod": "module example.com/project", "main.go": "package main\n", "main_test.go": "package main\n"})
	cfg := config.Default(root)
	cfg.Quality.CodeQL = config.CodeQLConfig{Enabled: true, Language: "python", Executable: "./scripts/codeql"}
	plan, err := BuildPlan(context.Background(), PlanOptions{Root: root, Config: cfg, Profile: "complete", Runner: &versionRunner{}, LookupExecutable: foundExecutable})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, gap := range plan.CoverageGaps {
		if gap.Code == "codeql-language-unmatched" {
			found = true
		}
	}
	if !found {
		t.Fatalf("python on a Go project produced no mismatch gap: %+v", plan.CoverageGaps)
	}
}
