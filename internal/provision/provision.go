// Package provision installs the quality tools that Ouro can fetch by itself.
// It installs only into an Ouro-owned directory under the project and never
// installs CodeQL, Sonar, or system packages.
package provision

import (
	"archive/tar"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"time"

	"github.com/VBenevides/Ouro/internal/gates"
	"github.com/VBenevides/Ouro/internal/process"
)

const (
	installTimeout   = 10 * time.Minute
	maxDownloadBytes = 300 << 20
	maxBinaryBytes   = 500 << 20
)

// Kind selects how a tool is installed.
type Kind string

const (
	// GoInstall builds a pinned Go module with `go install`.
	GoInstall Kind = "go"
	// PipVenv installs a pinned Python package into its own virtual environment.
	PipVenv Kind = "pip"
	// Archive downloads a release archive and checks its SHA-256 before use.
	Archive Kind = "archive"
)

// Asset is one release archive for one platform.
type Asset struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// Spec pins one installable tool.
type Spec struct {
	Tool        string
	Kind        Kind
	Package     string
	Version     string
	Binary      string
	Assets      []Asset // Archive tools: one entry for each platform
	Requires    string  // executable that must exist, for example "go"
	VersionArgs []string
}

//go:embed tools.lock.json
var lockData []byte

type lockTool struct {
	Kind    string  `json:"kind"`
	Version string  `json:"version"`
	Module  string  `json:"module"`
	Package string  `json:"package"`
	Assets  []Asset `json:"assets"`
}

type lockFile struct {
	SchemaVersion int                 `json:"schema_version"`
	Tools         map[string]lockTool `json:"tools"`
}

type toolMeta struct {
	binary   string
	requires string
	args     []string
	pkg      string // Go main package path below the module
}

// toolMetas holds what the lock file does not: the binary name and probe.
var toolMetas = map[string]toolMeta{
	"golangci-lint": {binary: "golangci-lint", args: []string{"--version"}},
	"ruff":          {binary: "ruff", args: []string{"--version"}},
	"gremlins":      {binary: "gremlins", args: []string{"--version"}},
	"govulncheck":   {binary: "govulncheck", requires: "go", args: []string{"-version"}, pkg: "/cmd/govulncheck"},
	"pip-audit":     {binary: "pip-audit", requires: "python3", args: []string{"--version"}},
}

var (
	catalog     = map[string]Spec{}
	catalogErr  error
	validSHA256 = func(value string) bool {
		if len(value) != 64 {
			return false
		}
		for _, char := range value {
			if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f') {
				return false
			}
		}
		return true
	}
)

func init() { catalog, catalogErr = loadCatalog(lockData) }

// CatalogError reports a damaged embedded lock file. Install refuses to run then.
func CatalogError() error { return catalogErr }

func loadCatalog(data []byte) (map[string]Spec, error) {
	var lock lockFile
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, fmt.Errorf("read tools.lock.json: %w", err)
	}
	if lock.SchemaVersion != 1 {
		return nil, fmt.Errorf("tools.lock.json schema version %d is not supported", lock.SchemaVersion)
	}
	result := make(map[string]Spec, len(lock.Tools))
	for name, tool := range lock.Tools {
		meta, ok := toolMetas[name]
		if !ok {
			continue
		}
		spec := Spec{Tool: name, Kind: Kind(tool.Kind), Version: tool.Version, Binary: meta.binary, Requires: meta.requires, VersionArgs: meta.args}
		switch spec.Kind {
		case Archive:
			for _, asset := range tool.Assets {
				if !validSHA256(asset.SHA256) {
					return nil, fmt.Errorf("tools.lock.json: %s %s/%s has no valid SHA-256", name, asset.OS, asset.Arch)
				}
				if parsed, err := url.Parse(asset.URL); err != nil || parsed.Scheme != "https" {
					return nil, fmt.Errorf("tools.lock.json: %s %s/%s needs an https URL", name, asset.OS, asset.Arch)
				}
			}
			spec.Assets = tool.Assets
		case GoInstall:
			spec.Package = tool.Module + meta.pkg
		case PipVenv:
			spec.Package = tool.Package
		default:
			return nil, fmt.Errorf("tools.lock.json: %s has unknown kind %q", name, tool.Kind)
		}
		result[name] = spec
	}
	return result, nil
}

// Lookup returns the install recipe for a tool, if Ouro can install it.
func Lookup(tool string) (Spec, bool) {
	spec, ok := catalog[tool]
	return spec, ok
}

// HomeDir is the shared Ouro directory. OURO_HOME overrides ~/.ouro.
func HomeDir() string {
	if value := os.Getenv("OURO_HOME"); value != "" {
		return value
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".ouro")
}

// ProjectDir is the project-local fallback directory.
func ProjectDir(root string) string { return filepath.Join(root, ".ouro") }

// ToolsDir holds the installed executables under an Ouro directory.
func ToolsDir(base string) string { return filepath.Join(base, "tools") }

// SearchDirs lists the Ouro tools directories in lookup order: home, then project.
func SearchDirs(root string) []string {
	dirs := []string{}
	if home := HomeDir(); home != "" {
		dirs = append(dirs, ToolsDir(home))
	}
	return append(dirs, ToolsDir(ProjectDir(root)))
}

// writable reports whether Ouro can create and remove files under base/tools.
func writable(base string) bool {
	if base == "" || os.MkdirAll(ToolsDir(base), 0o755) != nil {
		return false
	}
	probe, err := os.CreateTemp(ToolsDir(base), ".write-test-")
	if err != nil {
		return false
	}
	name := probe.Name()
	_ = probe.Close()
	return os.Remove(name) == nil
}

// InstallDir picks where to install: the shared home directory when Ouro can
// write there, otherwise the project directory.
func InstallDir(root, home string) string {
	if home == "" {
		home = HomeDir()
	}
	if writable(home) {
		return home
	}
	return ProjectDir(root)
}

// Guidance tells the user how to install a tool that Ouro does not install.
func Guidance(tool string) string {
	switch tool {
	case "codeql", "sonar-scanner", "sonar":
		return "configure " + tool + " yourself; Ouro never installs it"
	case "mypy", "pytest", "pyright":
		return "install " + tool + " in the project Python environment"
	case "go", "gofmt", "python", "python3", "cargo", "rustc", "node", "npm", "pnpm", "yarn", "dotnet", "java", "mvn", "gradle", "cmake", "ctest":
		return "install the " + tool + " toolchain with your system package manager"
	case "eslint", "prettier", "tsc", "biome":
		return "install " + tool + " in the project with its package manager"
	}
	return "install " + tool + " with your system package manager or set its path in the gate configuration"
}

// Installer installs tools with a runner so tests can replace the network.
type Installer struct {
	Root     string // project root; its .ouro directory is the fallback
	Home     string // shared Ouro directory; empty uses HomeDir
	Runner   process.Runner
	Lookup   func(string) (string, error)
	Progress io.Writer
	Client   *http.Client // downloads; nil uses a client with the install timeout
	OS, Arch string       // platform override; empty uses the running platform
}

// Install installs every spec. It stops at the first failure and leaves no
// partial tool behind, including after cancellation.
func (i Installer) Install(ctx context.Context, specs []Spec) error {
	for _, spec := range specs {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("install cancelled before %s: %w", spec.Tool, err)
		}
		if err := i.installOne(ctx, spec); err != nil {
			return fmt.Errorf("install %s %s: %w", spec.Tool, spec.Version, err)
		}
	}
	return nil
}

// Dir is the directory this installer writes to.
func (i Installer) Dir() string { return InstallDir(i.Root, i.Home) }

func (i Installer) runner() process.Runner {
	if i.Runner != nil {
		return i.Runner
	}
	return process.OSRunner{}
}

func (i Installer) installOne(ctx context.Context, spec Spec) error {
	if catalogErr != nil {
		return catalogErr
	}
	if _, exists := catalog[spec.Tool]; !exists {
		return errors.New("Ouro does not install this tool")
	}
	if i.Lookup != nil && spec.Requires != "" {
		if _, err := i.Lookup(spec.Requires); err != nil {
			return fmt.Errorf("%s is required to install it; %s", spec.Requires, Guidance(spec.Requires))
		}
	}
	base := i.Dir()
	if err := os.MkdirAll(ToolsDir(base), 0o755); err != nil {
		return err
	}
	if i.Progress != nil {
		_, _ = fmt.Fprintf(i.Progress, "Installing %s %s into %s\n", spec.Tool, spec.Version, ToolsDir(base))
	}
	switch spec.Kind {
	case Archive:
		return i.installArchive(ctx, spec, base)
	case GoInstall:
		return i.installGo(ctx, spec, base)
	case PipVenv:
		return i.installPip(ctx, spec, base)
	}
	return fmt.Errorf("unknown install kind %q", spec.Kind)
}

func (i Installer) platform() (string, string) {
	osName, arch := i.OS, i.Arch
	if osName == "" {
		osName = runtime.GOOS
	}
	if arch == "" {
		arch = runtime.GOARCH
	}
	return osName, arch
}

func (i Installer) installArchive(ctx context.Context, spec Spec, base string) error {
	osName, arch := i.platform()
	var asset *Asset
	for index := range spec.Assets {
		if spec.Assets[index].OS == osName && spec.Assets[index].Arch == arch {
			asset = &spec.Assets[index]
		}
	}
	if asset == nil {
		return fmt.Errorf("no %s archive for %s/%s; %s", spec.Tool, osName, arch, Guidance(spec.Tool))
	}
	stage, err := os.MkdirTemp(base, ".staging-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	archive := filepath.Join(stage, "download.tar.gz")
	if err := i.download(ctx, asset.URL, archive); err != nil {
		return err
	}
	if err := gates.VerifyManagedArtifact(archive, asset.SHA256); err != nil {
		return err
	}
	built := filepath.Join(stage, spec.Binary)
	if err := extractBinary(archive, spec.Binary, built); err != nil {
		return err
	}
	if err := i.probe(ctx, built, spec); err != nil {
		return err
	}
	return os.Rename(built, filepath.Join(ToolsDir(base), spec.Binary))
}

func (i Installer) download(ctx context.Context, address, destination string) error {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "https" {
		return fmt.Errorf("refusing to download %q: an https URL is required", address)
	}
	client := i.Client
	if client == nil {
		client = &http.Client{Timeout: installTimeout}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("cancelled: %w", ctx.Err())
		}
		return fmt.Errorf("download: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", parsed.Host, response.StatusCode)
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(file, io.LimitReader(response.Body, maxDownloadBytes+1))
	closeErr := file.Close()
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("cancelled: %w", ctx.Err())
	case copyErr != nil:
		return fmt.Errorf("download: %w", copyErr)
	case closeErr != nil:
		return closeErr
	case written > maxDownloadBytes:
		return errors.New("download is larger than the allowed size")
	}
	return nil
}

// extractBinary copies the first regular file named binary out of a tar.gz.
// It uses only the base name of the entry, so an entry path cannot escape.
func extractBinary(archive, binary, destination string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("read archive: %w", err)
	}
	defer func() { _ = gz.Close() }()
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("archive does not contain %s", binary)
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		if header.Typeflag != tar.TypeReg || path.Base(header.Name) != binary {
			continue
		}
		out, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(reader, maxBinaryBytes+1))
		closeErr := out.Close()
		if copyErr != nil {
			return fmt.Errorf("extract %s: %w", binary, copyErr)
		}
		if closeErr != nil {
			return closeErr
		}
		if written > maxBinaryBytes {
			return errors.New("binary is larger than the allowed size")
		}
		return nil
	}
}

func (i Installer) installGo(ctx context.Context, spec Spec, base string) error {
	stage, err := os.MkdirTemp(base, ".staging-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	result := i.runner().Run(ctx, process.Command{
		Executable:  "go",
		Args:        []string{"install", spec.Package + "@" + spec.Version},
		Label:       "install " + spec.Tool,
		Dir:         stage,
		Environment: map[string]string{"GOBIN": stage, "GOWORK": "off", "GOFLAGS": "-mod=mod"},
		Timeout:     installTimeout,
		Progress:    i.Progress,
	})
	if err := installFailure(ctx, result); err != nil {
		return err
	}
	built := filepath.Join(stage, spec.Binary)
	if err := i.probe(ctx, built, spec); err != nil {
		return err
	}
	return os.Rename(built, filepath.Join(ToolsDir(base), spec.Binary))
}

func (i Installer) installPip(ctx context.Context, spec Spec, base string) (err error) {
	venv := filepath.Join(base, "venvs", spec.Tool)
	if err := os.RemoveAll(venv); err != nil {
		return err
	}
	link := filepath.Join(ToolsDir(base), spec.Binary)
	defer func() {
		if err != nil {
			_ = os.RemoveAll(venv)
			_ = os.Remove(link)
		}
	}()
	steps := [][]string{{"-m", "venv", venv}, {"-m", "pip", "install", "--disable-pip-version-check", "--quiet", spec.Package + "==" + spec.Version}}
	for index, args := range steps {
		executable := "python3"
		if index == 1 {
			executable = filepath.Join(venv, "bin", "python")
		}
		result := i.runner().Run(ctx, process.Command{Executable: executable, Args: args, Label: "install " + spec.Tool, Dir: base, Timeout: installTimeout, Progress: i.Progress})
		if failure := installFailure(ctx, result); failure != nil {
			return failure
		}
	}
	installed := filepath.Join(venv, "bin", spec.Binary)
	if err := i.probe(ctx, installed, spec); err != nil {
		return err
	}
	_ = os.Remove(link)
	return os.Symlink(installed, link)
}

func (i Installer) probe(ctx context.Context, executable string, spec Spec) error {
	if len(spec.VersionArgs) == 0 {
		return nil
	}
	result := i.runner().Run(ctx, process.Command{Executable: executable, Args: spec.VersionArgs, Label: "check " + spec.Tool, Timeout: time.Minute})
	if err := installFailure(ctx, result); err != nil {
		return fmt.Errorf("version check failed: %w", err)
	}
	return nil
}

func installFailure(ctx context.Context, result process.Result) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("cancelled: %w", err)
	}
	if result.Passed() {
		return nil
	}
	detail := result.Err
	if len(result.Stderr) > 0 {
		text := string(result.Stderr)
		if len(text) > 400 {
			text = text[len(text)-400:]
		}
		detail += ": " + text
	}
	return errors.New(detail)
}
