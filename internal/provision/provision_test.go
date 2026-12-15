package provision

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/process"
)

type fake struct {
	commands []string
	failOn   string
	cancel   context.CancelFunc
	cancelOn string
}

func (f *fake) Run(_ context.Context, command process.Command) process.Result {
	line := command.Executable + " " + strings.Join(command.Args, " ")
	f.commands = append(f.commands, line)
	if f.cancel != nil && strings.Contains(line, f.cancelOn) {
		f.cancel()
		return process.Result{Status: process.StatusCancelled, Err: "process cancelled"}
	}
	if f.failOn != "" && strings.Contains(line, f.failOn) {
		return process.Result{Status: process.StatusFail, ExitCode: 1, Err: "boom"}
	}
	if gobin := command.Environment["GOBIN"]; gobin != "" {
		_ = os.WriteFile(filepath.Join(gobin, "govulncheck"), []byte("x"), 0o755)
	}
	return process.Result{Status: process.StatusPass}
}

func tarball(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(gz)
	for name, body := range entries {
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = writer.Write([]byte(body))
	}
	_ = writer.Close()
	_ = gz.Close()
	return buffer.Bytes()
}

func archiveSpec(server *httptest.Server, body []byte) Spec {
	sum := sha256.Sum256(body)
	return Spec{Tool: "ruff", Kind: Archive, Version: "1.0.0", Binary: "ruff", VersionArgs: []string{"--version"},
		Assets: []Asset{{OS: "linux", Arch: "amd64", URL: server.URL + "/ruff.tar.gz", SHA256: hex.EncodeToString(sum[:])}}}
}

func archiveServer(body []byte, status int) *httptest.Server {
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
}

// Tests install into <root>/home so they never touch the real ~/.ouro.
func installer(root string, server *httptest.Server, runner process.Runner) Installer {
	return Installer{Root: root, Home: filepath.Join(root, "home"), Runner: runner, Client: server.Client(), OS: "linux", Arch: "amd64"}
}

func TestLockFileLoadsWithFourPlatformsAndValidHashes(t *testing.T) {
	if err := CatalogError(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"golangci-lint", "ruff", "gremlins"} {
		spec, ok := Lookup(name)
		if !ok || spec.Kind != Archive || len(spec.Assets) != 4 {
			t.Fatalf("%s spec = %+v", name, spec)
		}
		for _, asset := range spec.Assets {
			if !validSHA256(asset.SHA256) || !strings.HasPrefix(asset.URL, "https://") {
				t.Errorf("%s asset %+v is not pinned", name, asset)
			}
		}
	}
	for _, name := range []string{"govulncheck", "pip-audit"} {
		if spec, ok := Lookup(name); !ok || spec.Version == "" {
			t.Errorf("%s missing from the lock file", name)
		}
	}
}

func TestLockFileRejectsBadHashAndPlainHTTP(t *testing.T) {
	good := `{"schema_version":1,"tools":{"ruff":{"kind":"archive","version":"1","assets":[{"os":"linux","arch":"amd64","url":"%s","sha256":"%s"}]}}}`
	hash := strings.Repeat("a", 64)
	cases := map[string]string{
		"bad hash":   strings.Replace(strings.Replace(good, "%s", "https://x/r.tar.gz", 1), "%s", "ABC", 1),
		"plain http": strings.Replace(strings.Replace(good, "%s", "http://x/r.tar.gz", 1), "%s", hash, 1),
		"bad schema": `{"schema_version":2,"tools":{}}`,
		"bad kind":   `{"schema_version":1,"tools":{"ruff":{"kind":"curl-pipe-sh"}}}`,
	}
	for name, data := range cases {
		if _, err := loadCatalog([]byte(data)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := loadCatalog([]byte(strings.Replace(strings.Replace(good, "%s", "https://x/r.tar.gz", 1), "%s", hash, 1))); err != nil {
		t.Errorf("valid lock rejected: %v", err)
	}
}

func TestArchiveInstallVerifiesHashAndPlacesBinary(t *testing.T) {
	body := tarball(t, map[string]string{"ruff-1.0/ruff": "#!/bin/sh\n", "ruff-1.0/README": "x"})
	server := archiveServer(body, 200)
	defer server.Close()
	root := t.TempDir()
	runner := &fake{}
	if err := installer(root, server, runner).Install(context.Background(), []Spec{archiveSpec(server, body)}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(ToolsDir(filepath.Join(root, "home")), "ruff"))
	if err != nil || string(data) != "#!/bin/sh\n" {
		t.Fatalf("binary = %q, %v", data, err)
	}
	if len(runner.commands) != 1 || !strings.HasSuffix(runner.commands[0], "--version") {
		t.Errorf("version probe = %v", runner.commands)
	}
}

func TestArchiveHashMismatchStopsInstall(t *testing.T) {
	body := tarball(t, map[string]string{"ruff": "real"})
	server := archiveServer(tarball(t, map[string]string{"ruff": "tampered"}), 200)
	defer server.Close()
	root := t.TempDir()
	runner := &fake{}
	err := installer(root, server, runner).Install(context.Background(), []Spec{archiveSpec(server, body)})
	if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("err = %v", err)
	}
	if len(runner.commands) != 0 {
		t.Errorf("an unverified binary ran: %v", runner.commands)
	}
	assertNoFiles(t, root)
}

func TestArchiveFailuresLeaveNoPartialTool(t *testing.T) {
	body := tarball(t, map[string]string{"ruff": "x"})
	for name, test := range map[string]struct {
		status int
		serve  []byte
		runner *fake
		want   string
	}{
		"http error":      {500, body, &fake{}, "HTTP 500"},
		"missing binary":  {200, tarball(t, map[string]string{"other": "x"}), &fake{}, "does not contain ruff"},
		"not an archive":  {200, []byte("plain"), &fake{}, "read archive"},
		"version failure": {200, body, &fake{failOn: "--version"}, "version check failed"},
	} {
		server := archiveServer(test.serve, test.status)
		spec := archiveSpec(server, test.serve)
		root := t.TempDir()
		err := installer(root, server, test.runner).Install(context.Background(), []Spec{spec})
		server.Close()
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: err = %v, want %q", name, err, test.want)
		}
		assertNoFiles(t, root)
	}
}

func TestCancelledDownloadLeavesNoPartialTool(t *testing.T) {
	body := tarball(t, map[string]string{"ruff": "x"})
	ctx, cancel := context.WithCancel(context.Background())
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()
	root := t.TempDir()
	err := installer(root, server, &fake{}).Install(ctx, []Spec{archiveSpec(server, body)})
	if err == nil || !strings.Contains(err.Error(), "cancel") {
		t.Fatalf("err = %v", err)
	}
	assertNoFiles(t, root)
}

func TestArchiveRefusesPlainHTTPAndMissingPlatform(t *testing.T) {
	body := tarball(t, map[string]string{"ruff": "x"})
	server := archiveServer(body, 200)
	defer server.Close()
	spec := archiveSpec(server, body)
	spec.Assets[0].URL = strings.Replace(spec.Assets[0].URL, "https://", "http://", 1)
	if err := installer(t.TempDir(), server, &fake{}).Install(context.Background(), []Spec{spec}); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("plain http: err = %v", err)
	}
	other := installer(t.TempDir(), server, &fake{})
	other.OS = "plan9"
	if err := other.Install(context.Background(), []Spec{archiveSpec(server, body)}); err == nil || !strings.Contains(err.Error(), "no ruff archive for plan9") {
		t.Errorf("platform: err = %v", err)
	}
}

func TestEntryPathCannotEscapeStagingDirectory(t *testing.T) {
	body := tarball(t, map[string]string{"../../escape/ruff": "x"})
	server := archiveServer(body, 200)
	defer server.Close()
	root := t.TempDir()
	if err := installer(root, server, &fake{}).Install(context.Background(), []Spec{archiveSpec(server, body)}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape")); err == nil {
		t.Error("archive entry escaped the staging directory")
	}
	if _, err := os.Stat(filepath.Join(ToolsDir(filepath.Join(root, "home")), "ruff")); err != nil {
		t.Error(err)
	}
}

func TestGoInstallPinsVersionAndPlacesBinary(t *testing.T) {
	root := t.TempDir()
	spec, _ := Lookup("govulncheck")
	runner := &fake{}
	if err := (Installer{Root: root, Home: filepath.Join(root, "home"), Runner: runner}).Install(context.Background(), []Spec{spec}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runner.commands[0], "/cmd/govulncheck@"+spec.Version) {
		t.Errorf("version not pinned: %v", runner.commands)
	}
	if _, err := os.Stat(filepath.Join(ToolsDir(filepath.Join(root, "home")), "govulncheck")); err != nil {
		t.Fatal(err)
	}
}

func TestCancelledGoInstallLeavesNoPartialTool(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	spec, _ := Lookup("govulncheck")
	err := (Installer{Root: root, Home: filepath.Join(root, "home"), Runner: &fake{cancel: cancel, cancelOn: "go install"}}).Install(ctx, []Spec{spec})
	if err == nil || !strings.Contains(err.Error(), "cancel") {
		t.Fatalf("err = %v", err)
	}
	assertNoFiles(t, root)
}

func TestPipInstallFailureRemovesVirtualEnvironment(t *testing.T) {
	root := t.TempDir()
	spec, _ := Lookup("pip-audit")
	_ = (Installer{Root: root, Home: filepath.Join(root, "home"), Runner: &fake{failOn: "pip install"}}).Install(context.Background(), []Spec{spec})
	if _, err := os.Stat(filepath.Join(root, "home", "venvs", "pip-audit")); err == nil {
		t.Error("virtual environment left after failure")
	}
}

func TestUnknownToolIsNotInstalled(t *testing.T) {
	err := (Installer{Root: t.TempDir(), Home: t.TempDir()}).Install(context.Background(), []Spec{{Tool: "codeql"}})
	if err == nil || !strings.Contains(err.Error(), "does not install") {
		t.Fatalf("err = %v", err)
	}
}

func TestRequiredToolchainMissingGivesGuidance(t *testing.T) {
	spec, _ := Lookup("govulncheck")
	err := (Installer{Root: t.TempDir(), Home: t.TempDir(), Lookup: func(string) (string, error) { return "", os.ErrNotExist }}).Install(context.Background(), []Spec{spec})
	if err == nil || !strings.Contains(err.Error(), "toolchain") {
		t.Fatalf("err = %v", err)
	}
}

func assertNoFiles(t *testing.T, root string) {
	t.Helper()
	var left []string
	_ = filepath.Walk(root, func(path string, info os.FileInfo, _ error) error {
		if info != nil && !info.IsDir() {
			left = append(left, path)
		}
		return nil
	})
	if staging, _ := filepath.Glob(filepath.Join(root, "home", ".staging-*")); len(staging) != 0 {
		left = append(left, staging...)
	}
	if len(left) != 0 {
		t.Errorf("files left behind: %v", left)
	}
}

func TestHomeDirHonorsOuroHomeAndDefaultsToUserHome(t *testing.T) {
	t.Setenv("OURO_HOME", "/custom/ouro")
	if HomeDir() != "/custom/ouro" {
		t.Errorf("HomeDir = %q", HomeDir())
	}
	t.Setenv("OURO_HOME", "")
	t.Setenv("HOME", "/home/someone")
	if got := HomeDir(); got != "/home/someone/.ouro" {
		t.Errorf("default HomeDir = %q", got)
	}
}

func TestSearchDirsListsHomeBeforeProject(t *testing.T) {
	t.Setenv("OURO_HOME", "/h")
	dirs := SearchDirs("/p")
	if len(dirs) != 2 || dirs[0] != "/h/tools" || dirs[1] != "/p/.ouro/tools" {
		t.Errorf("SearchDirs = %v", dirs)
	}
}

func TestInstallDirUsesHomeWhenWritableElseProject(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	if got := InstallDir(root, home); got != home {
		t.Errorf("writable home: got %q, want %q", got, home)
	}
	if _, err := os.Stat(ProjectDir(root)); err == nil {
		t.Error("project directory created although home was writable")
	}
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := InstallDir(root, filepath.Join(blocked, "ouro")); got != ProjectDir(root) {
		t.Errorf("unwritable home: got %q, want %q", got, ProjectDir(root))
	}
	if got := InstallDir(root, ""); got == "" {
		t.Error("empty home produced no directory")
	}
}

func TestInstallFallsBackToProjectWhenHomeIsNotWritable(t *testing.T) {
	body := tarball(t, map[string]string{"ruff": "bin"})
	server := archiveServer(body, 200)
	defer server.Close()
	root := t.TempDir()
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	in := installer(root, server, &fake{})
	in.Home = filepath.Join(blocked, "ouro")
	if err := in.Install(context.Background(), []Spec{archiveSpec(server, body)}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ToolsDir(ProjectDir(root)), "ruff")); err != nil {
		t.Errorf("tool not in the project fallback: %v", err)
	}
}

func TestInstallIntoHomeIsSharedAcrossProjects(t *testing.T) {
	body := tarball(t, map[string]string{"ruff": "bin"})
	server := archiveServer(body, 200)
	defer server.Close()
	home := t.TempDir()
	first := installer(t.TempDir(), server, &fake{})
	first.Home = home
	if err := first.Install(context.Background(), []Spec{archiveSpec(server, body)}); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if _, err := os.Stat(filepath.Join(ToolsDir(home), "ruff")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ProjectDir(other)); err == nil {
		t.Error("a second project got its own copy")
	}
}
