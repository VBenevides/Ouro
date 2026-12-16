package gates

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	ouroGit "github.com/VBenevides/Ouro/internal/git"
	"github.com/VBenevides/Ouro/internal/process"
)

func cargoGate(environment map[string]string) Gate {
	return Gate{Name: "rust-check", Language: "rust", Command: []string{"cargo", "check"}, Environment: environment}
}

func TestCargoTargetDefaultsToProjectCache(t *testing.T) {
	root := t.TempDir()
	runner := &inspectingRunner{}
	result := (Executor{Runner: runner}).Run(context.Background(), root, []Gate{cargoGate(nil)}, false)[0]
	want := filepath.Join(root, ".ouro", "quality", "target")
	if result.Status != Pass || runner.command.Environment["CARGO_TARGET_DIR"] != want {
		t.Fatalf("status=%s environment=%v", result.Status, runner.command.Environment)
	}
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("cache directory missing: %v", err)
	}
}

func TestCargoTargetOverridesAndFailuresAreVisible(t *testing.T) {
	root, explicit := t.TempDir(), filepath.Join(t.TempDir(), "cache")
	runner := &inspectingRunner{}
	result := (Executor{Runner: runner}).Run(context.Background(), root, []Gate{cargoGate(map[string]string{"CARGO_TARGET_DIR": explicit})}, false)[0]
	if result.Status != Pass || runner.command.Environment["CARGO_TARGET_DIR"] != explicit {
		t.Fatalf("explicit override result=%+v environment=%v", result, runner.command.Environment)
	}
	t.Setenv("CARGO_TARGET_DIR", filepath.Join(t.TempDir(), "ambient"))
	runner = &inspectingRunner{}
	(Executor{Runner: runner}).Run(context.Background(), root, []Gate{cargoGate(nil)}, false)
	if runner.command.Environment["CARGO_TARGET_DIR"] != filepath.Join(root, ".ouro", "quality", "target") {
		t.Fatalf("ambient variable was forwarded: %v", runner.command.Environment)
	}
	for name, environment := range map[string]map[string]string{"relative": {"CARGO_TARGET_DIR": "target"}, "empty": {"CARGO_TARGET_DIR": " "}} {
		runner = &inspectingRunner{}
		result = (Executor{Runner: runner}).Run(context.Background(), root, []Gate{cargoGate(environment)}, false)[0]
		if result.Status != Error || !strings.Contains(result.Detail, "CARGO_TARGET_DIR") || runner.command.Executable != "" {
			t.Fatalf("%s invalid override result=%+v", name, result)
		}
	}
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	result = (Executor{Runner: &inspectingRunner{}}).Run(context.Background(), root, []Gate{cargoGate(map[string]string{"CARGO_TARGET_DIR": filepath.Join(blocked, "cache")})}, false)[0]
	if result.Status != Error || !strings.Contains(result.Detail, "Cargo target directory") {
		t.Fatalf("invalid cache result=%+v", result)
	}
	// A read-only project root must fail before any Cargo cache directory exists.
	// The cache of an earlier sub-case would stay writable, so use a fresh root.
	readOnly := t.TempDir()
	if err := os.Chmod(readOnly, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(readOnly, 0o700) }()
	if os.Geteuid() != 0 {
		result = (Executor{Runner: &inspectingRunner{}}).Run(context.Background(), readOnly, []Gate{cargoGate(nil)}, false)[0]
		if result.Status != Error || !strings.Contains(result.Detail, "Cargo target directory") {
			t.Fatalf("read-only cache result=%+v", result)
		}
	}
}

func TestCargoTargetIsOnlyUsedForCargoGatesAndKeepsProjectTarget(t *testing.T) {
	root := t.TempDir()
	projectTarget := filepath.Join(root, "target", "keep")
	if err := os.MkdirAll(filepath.Dir(projectTarget), 0o700); err != nil || os.WriteFile(projectTarget, []byte("keep"), 0o600) != nil {
		t.Fatal("project target setup failed")
	}
	runner := &inspectingRunner{}
	(Executor{Runner: runner}).Run(context.Background(), root, []Gate{{Name: "go-test", Language: "go", Command: []string{"go", "test"}}}, false)
	if _, ok := runner.command.Environment["CARGO_TARGET_DIR"]; ok {
		t.Fatalf("non-Cargo gate received Cargo target: %v", runner.command.Environment)
	}
	(Executor{Runner: runner}).Run(context.Background(), root, []Gate{cargoGate(nil)}, false)
	if data, err := os.ReadFile(projectTarget); err != nil || string(data) != "keep" {
		t.Fatalf("project target changed: %q %v", data, err)
	}
}

type cargoRecordingRunner struct {
	mu      sync.Mutex
	targets []string
	err     bool
}

func (r *cargoRecordingRunner) Run(ctx context.Context, command process.Command) process.Result {
	r.mu.Lock()
	r.targets = append(r.targets, command.Environment["CARGO_TARGET_DIR"])
	r.mu.Unlock()
	if r.err {
		return process.Result{Status: process.StatusFail, ExitCode: 1}
	}
	if ctx.Err() != nil {
		return process.Result{Status: process.StatusCancelled}
	}
	return process.Result{Status: process.StatusPass}
}

func TestCargoTargetConcurrentFailureAndCancellationPreserveCache(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	runner := &cargoRecordingRunner{err: true}
	var wg sync.WaitGroup
	for _, root := range []string{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			(Executor{Runner: runner, MaxParallel: 2}).Run(context.Background(), root, []Gate{cargoGate(nil), cargoGate(nil)}, true)
		}()
	}
	wg.Wait()
	if len(runner.targets) != 4 {
		t.Fatalf("targets=%v", runner.targets)
	}
	seen := map[string]int{}
	for _, target := range runner.targets {
		seen[target]++
	}
	if len(seen) != 2 || seen[filepath.Join(first, ".ouro", "quality", "target")] != 2 || seen[filepath.Join(second, ".ouro", "quality", "target")] != 2 {
		t.Fatalf("cache collision or wrong target: %v", seen)
	}
	marker := filepath.Join(first, ".ouro", "quality", "target", "marker")
	if err := os.WriteFile(marker, []byte("cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	(Executor{Runner: &cargoRecordingRunner{}}).Run(ctx, first, []Gate{cargoGate(nil)}, false)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("cache removed after cancellation: %v", err)
	}
}

func cargoSource(t *testing.T, source string) string {
	t.Helper()
	root := t.TempDir()
	if output, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, output)
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := "[package]\nname = \"cache_probe\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"
	for name, content := range map[string]string{"Cargo.toml": manifest, "src/lib.rs": source} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func cargoMirrorBuild(t *testing.T, source, cache string) string {
	t.Helper()
	mirror, err := ouroGit.NewQualityMirror(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mirror.Close() }()
	command := exec.Command("cargo", "build", "--offline", "-v")
	command.Dir = mirror.Root
	command.Env = append(os.Environ(), "CARGO_TARGET_DIR="+cache, "CARGO_HOME="+filepath.Join(cache, "home"))
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("build failed in %s: %v\n%s", mirror.Root, err, output)
	}
	return string(output)
}

func TestRealCargoReusesAndInvalidatesPersistentCacheAcrossSourceCopies(t *testing.T) {
	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("cargo is unavailable")
	}
	cache := filepath.Join(t.TempDir(), "target")
	source := cargoSource(t, "pub fn value() -> u8 { 1 }\n")
	cold := cargoMirrorBuild(t, source, cache)
	warm := cargoMirrorBuild(t, source, cache)
	if !strings.Contains(cold, "Compiling cache_probe") || strings.Contains(warm, "Compiling cache_probe") || !strings.Contains(warm, "Fresh cache_probe") {
		t.Fatalf("cache was not reused across mirror paths\ncold:\n%s\nwarm:\n%s", cold, warm)
	}
	if err := os.WriteFile(filepath.Join(source, "src", "lib.rs"), []byte("pub fn value() -> u8 { 2 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed := cargoMirrorBuild(t, source, cache); !strings.Contains(changed, "Compiling cache_probe") {
		t.Fatalf("source change did not invalidate cache:\n%s", changed)
	}
}

func cargoMirrorBuildWith(t *testing.T, source, cache string, environment []string, arguments ...string) string {
	t.Helper()
	mirror, err := ouroGit.NewQualityMirror(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mirror.Close() }()
	command := exec.Command("cargo", append([]string{"build", "--offline", "-v"}, arguments...)...)
	command.Dir = mirror.Root
	command.Env = append(append(os.Environ(), "CARGO_TARGET_DIR="+cache, "CARGO_HOME="+filepath.Join(cache, "home")), environment...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("build failed in %s: %v\n%s", mirror.Root, err, output)
	}
	return string(output)
}

func TestRealCargoCacheInvalidatesFeatureProfileDependencyAndToolchain(t *testing.T) {
	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("cargo is unavailable")
	}
	cache := filepath.Join(t.TempDir(), "target")
	source := cargoSource(t, "pub fn value() -> u8 { 1 }\n")
	manifest := "[package]\nname = \"cache_probe\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[features]\nextra = []\n\n[dependencies]\nhelper = { path = \"helper\" }\n"
	for name, content := range map[string]string{
		"Cargo.toml":        manifest,
		"src/lib.rs":        "pub fn value() -> u8 { helper::value() }\n",
		"helper/Cargo.toml": "[package]\nname = \"helper\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
		"helper/src/lib.rs": "pub fn value() -> u8 { 1 }\n",
	} {
		path := filepath.Join(source, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil || os.WriteFile(path, []byte(content), 0o600) != nil {
			t.Fatalf("write %s failed", name)
		}
	}
	cargoMirrorBuildWith(t, source, cache, nil)
	if warm := cargoMirrorBuildWith(t, source, cache, nil); strings.Contains(warm, "Compiling") {
		t.Fatalf("baseline was not warm:\n%s", warm)
	}
	if output := cargoMirrorBuildWith(t, source, cache, nil, "--features", "extra"); !strings.Contains(output, "Compiling cache_probe") {
		t.Fatalf("feature change did not rebuild:\n%s", output)
	}
	if output := cargoMirrorBuildWith(t, source, cache, nil, "--release"); !strings.Contains(output, "Compiling cache_probe") {
		t.Fatalf("profile change did not rebuild:\n%s", output)
	}
	if err := os.WriteFile(filepath.Join(source, "helper", "src", "lib.rs"), []byte("pub fn value() -> u8 { 2 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if output := cargoMirrorBuildWith(t, source, cache, nil); !strings.Contains(output, "Compiling helper") {
		t.Fatalf("dependency change did not rebuild:\n%s", output)
	}
	realRustc, err := exec.LookPath("rustc")
	if err != nil {
		t.Skip("rustc is unavailable")
	}
	wrapper := filepath.Join(t.TempDir(), "rustc-wrapper")
	script := "#!/bin/sh\nif [ \"$1\" = \"-vV\" ]; then\n  \"" + realRustc + "\" \"$@\" | sed 's/^release: .*/release: 0.0.0-ouro-cache-test/'\n  exit 0\nfi\nexec \"" + realRustc + "\" \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if output := cargoMirrorBuildWith(t, source, cache, []string{"RUSTC=" + wrapper}); !strings.Contains(output, "Compiling cache_probe") {
		t.Fatalf("toolchain identity change did not rebuild:\n%s", output)
	}
}
