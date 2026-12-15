package languages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
)

func detectFixture(t *testing.T, files map[string]string) (string, []Detection) {
	t.Helper()
	root := t.TempDir()
	writeLanguageFixture(t, root, files)
	detections, err := Detect(root)
	if err != nil {
		t.Fatal(err)
	}
	return root, detections
}

func applicableGates(t *testing.T, root string, detections []Detection, level string) map[string][]string {
	t.Helper()
	cfg := config.Default(root)
	cfg.Languages = map[string]config.LanguageConfig{}
	for _, language := range []string{"java", "csharp", "c", "cpp"} {
		cfg.Languages[language] = config.LanguageConfig{Mode: "enabled", Level: level}
	}
	candidates, err := Resolve(root, cfg, detections)
	if err != nil {
		t.Fatal(err)
	}
	result := map[string][]string{}
	for _, candidate := range candidates {
		if candidate.Applicable && !candidate.Disabled {
			result[candidate.Gate.Name] = candidate.Gate.Command
		}
	}
	return result
}

func findDetection(detections []Detection, language string) *Detection {
	for index := range detections {
		if detections[index].Language == language {
			return &detections[index]
		}
	}
	return nil
}

func TestNativeLanguagesAreSupported(t *testing.T) {
	for _, language := range []string{"java", "csharp", "c", "cpp"} {
		if !supportedLanguage(language) {
			t.Errorf("%s is not supported", language)
		}
	}
}

func TestNativeEmptyProjectDetectsNothing(t *testing.T) {
	_, detections := detectFixture(t, map[string]string{"README.md": "x"})
	if len(detections) != 0 {
		t.Fatalf("empty project detected: %+v", detections)
	}
}

func TestNativeSingleStraySourceIsIgnored(t *testing.T) {
	_, detections := detectFixture(t, map[string]string{"main.c": "int main(void){return 0;}", "App.java": "class App {}"})
	if len(detections) != 0 {
		t.Fatalf("stray sources activated profiles: %+v", detections)
	}
}

func TestNativeHeaderSharedBetweenCAndCpp(t *testing.T) {
	_, c := detectFixture(t, map[string]string{"a.c": "", "b.c": "", "a.h": ""})
	if findDetection(c, "c") == nil || findDetection(c, "cpp") != nil {
		t.Fatalf("C-only project with a header: %+v", c)
	}
	_, cpp := detectFixture(t, map[string]string{"a.cpp": "", "b.cpp": "", "a.h": ""})
	if findDetection(cpp, "cpp") == nil || findDetection(cpp, "c") != nil {
		t.Fatalf("C++ project with a .h header: %+v", cpp)
	}
}

func TestNativeMixedCAndCppComponentsStaySeparate(t *testing.T) {
	_, detections := detectFixture(t, map[string]string{
		"CMakeLists.txt": "project(x)", "c/a.c": "", "c/b.c": "", "cpp/a.cpp": "", "cpp/b.cpp": "",
	})
	if findDetection(detections, "c") == nil || findDetection(detections, "cpp") == nil {
		t.Fatalf("mixed project: %+v", detections)
	}
}

func TestNativeMonorepoComponentsHaveOwnRoots(t *testing.T) {
	root, detections := detectFixture(t, map[string]string{
		"svc/a/pom.xml": "<project/>", "svc/a/src/main/java/A.java": "class A {}",
		"svc/b/build.gradle": "plugins {}", "svc/b/src/main/java/B.java": "class B {}",
		"tools/App.sln": "", "tools/Program.cs": "",
	})
	roots := map[string]bool{}
	for _, detection := range detections {
		roots[detection.Language+":"+strings.TrimPrefix(detection.Root, root+string(filepath.Separator))] = true
	}
	for _, want := range []string{"java:svc/a", "java:svc/b", "csharp:tools"} {
		if !roots[want] {
			t.Errorf("missing component %s in %v", want, roots)
		}
	}
}

func TestNativeCmakeFastGatesAndMissingCompileDatabase(t *testing.T) {
	root, detections := detectFixture(t, map[string]string{
		"CMakeLists.txt": "project(x)", "src/a.c": "", "src/b.c": "", "tests/t.c": "",
		".clang-format":     "BasedOnStyle: LLVM",
		"CMakePresets.json": `{"version":6,"workflowPresets":[{"name":"ci"}]}`,
	})
	gatesByName := applicableGates(t, root, detections, "fast")
	if _, ok := gatesByName["c-tidy"]; ok {
		t.Fatalf("clang-tidy ran without compile_commands.json: %v", gatesByName)
	}
	for _, name := range []string{"c-format", "c-lint", "c-test"} {
		if _, ok := gatesByName[name]; !ok {
			t.Errorf("missing gate %s in %v", name, gatesByName)
		}
	}
	if got := strings.Join(gatesByName["c-test"], " "); got != "cmake --workflow --preset ci" {
		t.Errorf("c-test command = %q", got)
	}
	if got := strings.Join(gatesByName["c-format"], " "); !strings.HasPrefix(got, "clang-format --dry-run -Werror ") {
		t.Errorf("c-format command = %q", got)
	}
}

func TestNativeClangTidyUsesCompileDatabaseWhenPresent(t *testing.T) {
	root, detections := detectFixture(t, map[string]string{
		"CMakeLists.txt": "project(x)", "src/a.cpp": "", "src/b.cpp": "", "a.h": "", "compile_commands.json": "[]",
	})
	command := strings.Join(applicableGates(t, root, detections, "fast")["cpp-tidy"], " ")
	if !strings.HasPrefix(command, "clang-tidy --quiet -p . ") || strings.Contains(command, ".h") {
		t.Fatalf("cpp-tidy command = %q", command)
	}
}

func TestNativeMissingFormatConfigSkipsFormat(t *testing.T) {
	root, detections := detectFixture(t, map[string]string{"a.c": "", "b.c": ""})
	if _, ok := applicableGates(t, root, detections, "fast")["c-format"]; ok {
		t.Fatal("c-format ran without .clang-format")
	}
}

func TestJavaMavenVersusGradleAndWrapper(t *testing.T) {
	root, detections := detectFixture(t, map[string]string{
		"m/pom.xml": "<project><plugin>spotless-maven-plugin</plugin><plugin>pitest-maven</plugin></project>", "m/src/test/java/ATest.java": "", "m/src/main/java/A.java": "",
		"g/build.gradle": "plugins { id 'checkstyle' }", "g/gradlew": "", "g/src/test/java/BTest.java": "", "g/src/main/java/B.java": "",
	})
	var maven, gradle Detection
	for _, detection := range detections {
		if detection.Language != "java" {
			continue
		}
		if strings.HasSuffix(detection.Root, "/m") {
			maven = detection
		} else {
			gradle = detection
		}
	}
	mavenGates := applicableGates(t, root, []Detection{maven}, "complete")
	if got := strings.Join(mavenGates["java-format"], " "); got != "mvn -B -q spotless:check" {
		t.Errorf("maven format = %q", got)
	}
	if _, ok := mavenGates["java-mutation"]; !ok {
		t.Error("maven project with PIT omitted java-mutation")
	}
	gradleGates := applicableGates(t, root, []Detection{gradle}, "fast")
	if got := strings.Join(gradleGates["java-checkstyle"], " "); got != "./gradlew --console=plain -q checkstyleMain" {
		t.Errorf("gradle checkstyle = %q", got)
	}
	if _, ok := gradleGates["java-format"]; ok {
		t.Error("gradle project without Spotless ran java-format")
	}
}

func TestJavaWithoutBuildFileSkipsBuildGates(t *testing.T) {
	root, detections := detectFixture(t, map[string]string{"A.java": "class A {}", "B.java": "class B {}"})
	gatesByName := applicableGates(t, root, detections, "complete")
	if _, ok := gatesByName["java-build"]; ok {
		t.Fatalf("java-build ran without a build file: %v", gatesByName)
	}
}

func TestCSharpSolutionTargetAndAmbiguity(t *testing.T) {
	root, detections := detectFixture(t, map[string]string{
		"App.sln": "", "App.csproj": "<Project/>", "P.cs": "", "AppTests.cs": "",
	})
	gatesByName := applicableGates(t, root, detections, "complete")
	if got := strings.Join(gatesByName["csharp-format"], " "); got != "dotnet format App.sln --verify-no-changes" {
		t.Errorf("csharp-format = %q", got)
	}
	if got := strings.Join(gatesByName["csharp-dependency-audit"], " "); !strings.Contains(got, "-warnaserror:NU1901,NU1902,NU1903,NU1904") {
		t.Errorf("csharp audit = %q", got)
	}
	if _, ok := gatesByName["csharp-mutation"]; ok {
		t.Error("csharp-mutation ran without stryker-config.json")
	}
	ambiguous, detections2 := detectFixture(t, map[string]string{"A.sln": "", "B.sln": "", "P.cs": "", "Q.cs": ""})
	if _, ok := applicableGates(t, ambiguous, detections2, "fast")["csharp-build"]; ok {
		t.Error("csharp-build ran with two solutions in one folder")
	}
}

func TestNativeBuildDirectoryDoesNotCreateComponent(t *testing.T) {
	root := t.TempDir()
	writeLanguageFixture(t, root, map[string]string{"build/a.c": "", "build/b.c": "", "src/only.c": ""})
	detections, err := Detect(root)
	if err != nil || len(detections) != 0 {
		t.Fatalf("build output activated a profile: %+v, %v", detections, err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal(err)
	}
}
