package languages

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/VBenevides/Ouro/internal/gates"
)

const (
	javaLanguage   = "java"
	csharpLanguage = "csharp"
	cLanguage      = "c"
	cppLanguage    = "cpp"
	mavenTool      = "maven"
	gradleTool     = "gradle"
	dotnetCommand  = "dotnet"
	cmakeCommand   = "cmake"
	nugetAuditFlag = "-warnaserror:NU1901,NU1902,NU1903,NU1904"
)

// toolMarkers maps a gate name to the tool evidence it needs. The gate stays in
// the catalog but is not applicable until the project configures the tool.
var toolMarkers = map[string]struct{ tool, reason string }{
	"python-mutation":         {"mutmut", "Optional mutation tool is not configured for this component."},
	"go-mutation":             {"gremlins", "Optional mutation tool is not configured for this component. Add .gremlins.yaml."},
	"rust-mutation":           {"cargo-mutants", "Optional mutation tool is not configured for this component."},
	"javascript-mutation":     {"stryker", "Optional mutation tool is not configured for this component."},
	"typescript-mutation":     {"stryker", "Optional mutation tool is not configured for this component."},
	"csharp-mutation":         {"dotnet-stryker", "Optional mutation tool is not configured for this component. Add stryker-config.json."},
	"java-mutation":           {"pitest", "Optional mutation tool is not configured for this component. Add the PIT plugin to the build file."},
	"java-build":              {"build-tool", "No pom.xml or build.gradle file was found for this component."},
	"java-test":               {"build-tool", "No pom.xml or build.gradle file was found for this component."},
	"csharp-format":           {"dotnet-target", "No single .sln or .csproj file was found for this component."},
	"csharp-build":            {"dotnet-target", "No single .sln or .csproj file was found for this component."},
	"csharp-test":             {"dotnet-target", "No single .sln or .csproj file was found for this component."},
	"csharp-dependency-audit": {"dotnet-target", "No single .sln or .csproj file was found for this component."},
	"java-format":             {"spotless", "Spotless is not configured in the Maven or Gradle build file."},
	"java-checkstyle":         {"checkstyle", "Checkstyle is not configured in the Maven or Gradle build file."},
	"java-pmd":                {"pmd", "PMD is not configured in the Maven or Gradle build file."},
	"java-spotbugs":           {"spotbugs", "SpotBugs is not configured in the Maven or Gradle build file."},
	"java-dependency-audit":   {"dependency-check", "OWASP Dependency-Check is not configured in the Maven or Gradle build file."},
	"c-format":                {"clang-format", "No .clang-format file was found for this component."},
	"cpp-format":              {"clang-format", "No .clang-format file was found for this component."},
	"c-tidy":                  {"compile-db", "No compile_commands.json was found for this component. clang-tidy needs a compilation database."},
	"cpp-tidy":                {"compile-db", "No compile_commands.json was found for this component. clang-tidy needs a compilation database."},
	"c-test":                  {"cmake-workflow", "No CMake workflow preset was found. Add a workflowPresets entry or override the gate command."},
	"cpp-test":                {"cmake-workflow", "No CMake workflow preset was found. Add a workflowPresets entry or override the gate command."},
}

func toolValue(tools []string, name string) (string, bool) {
	for _, tool := range tools {
		if tool == name {
			return "", true
		}
		if value, ok := strings.CutPrefix(tool, name+"="); ok {
			return value, true
		}
	}
	return "", false
}

func nativeSourceExt(ext string) bool {
	switch ext {
	case ".c", ".h", ".cc", ".cpp", ".cxx", ".hpp", ".hxx", ".hh":
		return true
	}
	return false
}

func cppSourceExt(ext string) bool {
	switch ext {
	case ".cc", ".cpp", ".cxx", ".hpp", ".hxx", ".hh":
		return true
	}
	return false
}

func nativeTestSource(file fileRecord) bool {
	name := strings.ToLower(file.Name)
	path := "/" + strings.ToLower(filepath.ToSlash(file.Path)) + "/"
	base := strings.TrimSuffix(name, filepath.Ext(name))
	return strings.Contains(path, "/test/") || strings.Contains(path, "/tests/") || strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test")
}

func javaTestSource(file fileRecord) bool {
	name := strings.ToLower(file.Name)
	path := "/" + strings.ToLower(filepath.ToSlash(file.Path)) + "/"
	return strings.Contains(path, "/src/test/") || strings.HasSuffix(name, "test.java") || strings.HasSuffix(name, "tests.java")
}

func csharpTestSource(file fileRecord) bool {
	name := strings.ToLower(file.Name)
	path := strings.ToLower(filepath.ToSlash(file.Path))
	return strings.HasSuffix(name, "tests.cs") || strings.HasSuffix(name, "test.cs") || strings.Contains(path, ".tests/") || strings.Contains(path, ".test/") || strings.HasPrefix(path, "tests/") || strings.Contains(path, "/tests/")
}

// cppComponents lists components that hold C++-only sources. A shared .h file
// belongs to C++ in those components and to C everywhere else.
func cppComponents(files []fileRecord, roots map[string][]string) map[string]bool {
	result := map[string]bool{}
	for _, file := range files {
		if cppSourceExt(strings.ToLower(filepath.Ext(file.Name))) || isCppOnlySource(strings.ToLower(file.Name)) {
			result[componentFor(file.Root, cppLanguage, roots)] = true
		}
	}
	return result
}

func isCppOnlySource(name string) bool {
	return strings.HasSuffix(name, ".cpp") || strings.HasSuffix(name, ".cc") || strings.HasSuffix(name, ".cxx")
}

var javaPluginMarkers = []struct{ needle, tool string }{
	{"spotless", "spotless"},
	{"checkstyle", "checkstyle"},
	{"spotbugs", "spotbugs"},
	{"maven-pmd-plugin", "pmd"},
	{"gradle.plugin.pmd", "pmd"},
	{"pmd", "pmd"},
	{"pitest", "pitest"},
	{"dependency-check", "dependency-check"},
	{"dependencycheck", "dependency-check"},
}

// addBuildToolEvidence records build systems and optional tools. It runs after
// all sources are collected so a lone build file never creates a component.
func addBuildToolEvidence(files []fileRecord, roots map[string][]string, sets map[string]map[string]*evidenceSet) {
	dotnetFiles := map[string][]string{}
	for _, file := range files {
		name := strings.ToLower(file.Name)
		switch {
		case name == "pom.xml":
			addJavaBuild(file, roots, sets, mavenTool, true)
		case name == "build.gradle" || name == "build.gradle.kts":
			addJavaBuild(file, roots, sets, gradleTool, true)
		case name == "mvnw":
			addToolTo(sets, javaLanguage, componentFor(file.Root, javaLanguage, roots), "mvnw")
		case name == "gradlew":
			addToolTo(sets, javaLanguage, componentFor(file.Root, javaLanguage, roots), "gradlew")
		case name == ".clang-format":
			for _, language := range []string{cLanguage, cppLanguage} {
				addToolTo(sets, language, componentFor(file.Root, language, roots), "clang-format")
			}
		case name == "compile_commands.json":
			for _, language := range []string{cLanguage, cppLanguage} {
				component := componentFor(file.Root, language, roots)
				if rel, err := filepath.Rel(component, file.Root); err == nil && !strings.HasPrefix(rel, "..") {
					addToolTo(sets, language, component, "compile-db="+filepath.ToSlash(rel))
				}
			}
		case name == "cmakepresets.json":
			if preset := workflowPreset(file); preset != "" {
				for _, language := range []string{cLanguage, cppLanguage} {
					addToolTo(sets, language, componentFor(file.Root, language, roots), "cmake-workflow="+preset)
				}
			}
		case name == "stryker-config.json":
			addToolTo(sets, csharpLanguage, componentFor(file.Root, csharpLanguage, roots), "dotnet-stryker")
		case strings.HasSuffix(name, ".sln") || strings.HasSuffix(name, ".csproj"):
			dotnetFiles[file.Root] = append(dotnetFiles[file.Root], file.Name)
		}
	}
	for _, language := range []string{cLanguage, cppLanguage} {
		for component := range sets[language] {
			if _, err := os.Stat(filepath.Join(component, "build", "compile_commands.json")); err == nil {
				addToolTo(sets, language, component, "compile-db=build")
			}
		}
	}
	for root, names := range dotnetFiles {
		if target := dotnetTarget(names); target != "" {
			addToolTo(sets, csharpLanguage, componentFor(root, csharpLanguage, roots), "dotnet-target="+target)
		}
	}
}

func addToolTo(sets map[string]map[string]*evidenceSet, language, component, tool string) {
	if set := sets[language][component]; set != nil {
		set.tools = append(set.tools, tool)
	}
}

func addJavaBuild(file fileRecord, roots map[string][]string, sets map[string]map[string]*evidenceSet, buildTool string, scan bool) {
	component := componentFor(file.Root, javaLanguage, roots)
	set := sets[javaLanguage][component]
	if set == nil {
		return
	}
	set.tools = append(set.tools, buildTool)
	if !scan {
		return
	}
	data, err := os.ReadFile(filepath.Join(file.Root, file.Name))
	if err != nil {
		return
	}
	text := strings.ToLower(string(data))
	for _, marker := range javaPluginMarkers {
		if strings.Contains(text, marker.needle) {
			set.tools = append(set.tools, marker.tool)
		}
	}
}

func workflowPreset(file fileRecord) string {
	data, err := os.ReadFile(filepath.Join(file.Root, file.Name))
	if err != nil {
		return ""
	}
	var presets struct {
		Workflow []struct {
			Name string `json:"name"`
		} `json:"workflowPresets"`
	}
	if json.Unmarshal(data, &presets) != nil {
		return ""
	}
	names := make([]string, 0, len(presets.Workflow))
	for _, preset := range presets.Workflow {
		if strings.TrimSpace(preset.Name) != "" {
			names = append(names, preset.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	for _, preferred := range []string{"ci", "test", "default"} {
		for _, name := range names {
			if name == preferred {
				return name
			}
		}
	}
	return names[0]
}

// dotnetTarget picks the one solution, or the one project when there is no
// solution. It returns an empty string when the choice is ambiguous.
func dotnetTarget(names []string) string {
	var solutions, projects []string
	for _, name := range names {
		if strings.HasSuffix(strings.ToLower(name), ".sln") {
			solutions = append(solutions, name)
		} else {
			projects = append(projects, name)
		}
	}
	if len(solutions) == 1 {
		return solutions[0]
	}
	if len(solutions) == 0 && len(projects) == 1 {
		return projects[0]
	}
	return ""
}

func nativeFiles(root string, d Detection, sourcesOnly bool) []string {
	component := d.Root
	result := make([]string, 0, len(d.Evidence))
	for _, evidence := range d.Evidence {
		if evidence.Kind != "source" && evidence.Kind != "test" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(evidence.Path))
		if !nativeSourceExt(ext) || sourcesOnly && (ext == ".h" || ext == ".hpp" || ext == ".hxx" || ext == ".hh") {
			continue
		}
		rel, err := filepath.Rel(component, filepath.Join(root, filepath.FromSlash(evidence.Path)))
		if err != nil {
			continue
		}
		result = append(result, filepath.ToSlash(rel))
	}
	sort.Strings(result)
	return result
}

func nativeProfile(root string, d Detection, level string) []gates.Gate {
	if !profileIncludes(level, "fast") {
		return nil
	}
	name := d.Language
	result := make([]gates.Gate, 0, 4)
	if files := nativeFiles(root, d, false); len(files) > 0 {
		format := append([]string{"clang-format", "--dry-run", "-Werror"}, files...)
		result = append(result, profileGate(d, name+"-format", "formatting", format, "fast"))
	}
	result = append(result, profileGate(d, name+"-lint", "linting", []string{"cppcheck", "--quiet", "--error-exitcode=1", "--enable=warning,performance,portability", "--inline-suppr", "."}, "fast"))
	if files := nativeFiles(root, d, true); len(files) > 0 {
		database, _ := toolValue(d.Tools, "compile-db")
		if database == "" {
			database = "."
		}
		tidy := append([]string{"clang-tidy", "--quiet", "-p", database}, files...)
		result = append(result, profileGate(d, name+"-tidy", "linting", tidy, "fast"))
	}
	workflow, _ := toolValue(d.Tools, "cmake-workflow")
	if workflow == "" {
		workflow = "default"
	}
	return append(result, profileGate(d, name+"-test", "testing", []string{cmakeCommand, "--workflow", "--preset", workflow}, "fast"))
}

func javaCommand(d Detection, maven, gradle []string) []string {
	if _, ok := toolValue(d.Tools, mavenTool); ok || !hasTool(d.Tools, gradleTool) {
		executable := "mvn"
		if hasTool(d.Tools, "mvnw") {
			executable = "./mvnw"
		}
		return append([]string{executable, "-B", "-q"}, maven...)
	}
	executable := gradleTool
	if hasTool(d.Tools, "gradlew") {
		executable = "./gradlew"
	}
	return append([]string{executable, "--console=plain", "-q"}, gradle...)
}

func hasTool(tools []string, name string) bool {
	_, ok := toolValue(tools, name)
	return ok
}

func javaProfile(d Detection, level string) []gates.Gate {
	result := make([]gates.Gate, 0)
	if profileIncludes(level, "fast") {
		result = append(result,
			profileGate(d, "java-format", "formatting", javaCommand(d, []string{"spotless:check"}, []string{"spotlessCheck"}), "fast"),
			profileGate(d, "java-build", typeCheckName, javaCommand(d, []string{"compile"}, []string{"compileJava"}), "fast"),
			profileGate(d, "java-checkstyle", "linting", javaCommand(d, []string{"checkstyle:check"}, []string{"checkstyleMain"}), "fast"),
			profileGate(d, "java-pmd", "linting", javaCommand(d, []string{"pmd:check"}, []string{"pmdMain"}), "fast"),
			profileGate(d, "java-spotbugs", "static", javaCommand(d, []string{"compile", "spotbugs:check"}, []string{"spotbugsMain"}), "fast"),
			profileGate(d, "java-test", "testing", javaCommand(d, []string{"test"}, []string{"test"}), "fast"))
	}
	if profileIncludes(level, "complete") {
		result = append(result, profileGate(d, "java-dependency-audit", "dependency", javaCommand(d, []string{"org.owasp:dependency-check-maven:check", "-DfailBuildOnCVSS=7"}, []string{"dependencyCheckAnalyze"}), "complete"))
	}
	if level == "complete" {
		result = append(result, profileGate(d, "java-mutation", "mutation", javaCommand(d, []string{"test-compile", "org.pitest:pitest-maven:mutationCoverage"}, []string{"pitest"}), "complete"))
	}
	return result
}

func dotnetArgs(d Detection, args ...string) []string {
	command := append([]string{dotnetCommand}, args...)
	if target, ok := toolValue(d.Tools, "dotnet-target"); ok && target != "" {
		command = append(command[:2:2], append([]string{target}, command[2:]...)...)
	}
	return command
}

func csharpProfile(d Detection, level string) []gates.Gate {
	result := make([]gates.Gate, 0)
	if profileIncludes(level, "fast") {
		result = append(result,
			profileGate(d, "csharp-format", "formatting", dotnetArgs(d, "format", "--verify-no-changes"), "fast"),
			profileGate(d, "csharp-build", typeCheckName, dotnetArgs(d, "build", "--nologo", "-warnaserror"), "fast"),
			profileGate(d, "csharp-test", "testing", dotnetArgs(d, "test", "--nologo"), "fast"))
	}
	if profileIncludes(level, "complete") {
		audit := dotnetArgs(d, "restore", "--force", "-p:NuGetAudit=true", "-p:NuGetAuditMode=all", nugetAuditFlag)
		result = append(result, profileGate(d, "csharp-dependency-audit", "dependency", audit, "complete"))
	}
	if level == "complete" {
		result = append(result, profileGate(d, "csharp-mutation", "mutation", []string{dotnetCommand, "stryker"}, "complete"))
	}
	return result
}
