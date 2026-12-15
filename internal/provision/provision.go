// Package provision installs the quality tools that Ouro can fetch by itself.
// It installs only into an Ouro-owned directory under the project and never
// installs CodeQL, Sonar, or system packages.
package provision

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/VBenevides/Ouro/internal/gates"
	"github.com/VBenevides/Ouro/internal/process"
)

const installTimeout = 10 * time.Minute

// Kind selects how a tool is installed.
type Kind string

const (
	// GoInstall builds a pinned Go module with `go install`.
	GoInstall Kind = "go"
	// PipVenv installs a pinned Python package into its own virtual environment.
	PipVenv Kind = "pip"
)

// Spec pins one installable tool.
type Spec struct {
	Tool        string
	Kind        Kind
	Package     string
	Version     string
	Binary      string
	SHA256      string // optional; verified for built binaries when set
	Requires    string // executable that must exist, for example "go"
	VersionArgs []string
}

var catalog = map[string]Spec{
	"golangci-lint": {Tool: "golangci-lint", Kind: GoInstall, Package: "github.com/golangci/golangci-lint/v2/cmd/golangci-lint", Version: "v2.16.0", Binary: "golangci-lint", Requires: "go", VersionArgs: []string{"--version"}},
	"govulncheck":   {Tool: "govulncheck", Kind: GoInstall, Package: "golang.org/x/vuln/cmd/govulncheck", Version: "v1.11.0", Binary: "govulncheck", Requires: "go", VersionArgs: []string{"-version"}},
	"gremlins":      {Tool: "gremlins", Kind: GoInstall, Package: "github.com/go-gremlins/gremlins/cmd/gremlins", Version: "v0.9.0", Binary: "gremlins", Requires: "go", VersionArgs: []string{"--version"}},
	"ruff":          {Tool: "ruff", Kind: PipVenv, Package: "ruff", Version: "0.17.7", Binary: "ruff", Requires: "python3", VersionArgs: []string{"--version"}},
	"pip-audit":     {Tool: "pip-audit", Kind: PipVenv, Package: "pip-audit", Version: "2.10.1", Binary: "pip-audit", Requires: "python3", VersionArgs: []string{"--version"}},
}

// Lookup returns the install recipe for a tool, if Ouro can install it.
func Lookup(tool string) (Spec, bool) {
	spec, ok := catalog[tool]
	return spec, ok
}

// ToolsDir is the Ouro-owned tool directory for a project.
func ToolsDir(root string) string { return filepath.Join(root, ".ouro", "tools") }

// BinDir holds the installed executables. Ouro puts it on PATH for gates.
func BinDir(root string) string { return filepath.Join(ToolsDir(root), "bin") }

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
	Root     string
	Runner   process.Runner
	Lookup   func(string) (string, error)
	Progress io.Writer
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

func (i Installer) runner() process.Runner {
	if i.Runner != nil {
		return i.Runner
	}
	return process.OSRunner{}
}

func (i Installer) installOne(ctx context.Context, spec Spec) error {
	if _, exists := catalog[spec.Tool]; !exists {
		return errors.New("Ouro does not install this tool")
	}
	if i.Lookup != nil {
		if _, err := i.Lookup(spec.Requires); err != nil {
			return fmt.Errorf("%s is required to install it; %s", spec.Requires, Guidance(spec.Requires))
		}
	}
	if err := os.MkdirAll(BinDir(i.Root), 0o755); err != nil {
		return err
	}
	if i.Progress != nil {
		_, _ = fmt.Fprintf(i.Progress, "Installing %s %s into %s\n", spec.Tool, spec.Version, ToolsDir(i.Root))
	}
	switch spec.Kind {
	case GoInstall:
		return i.installGo(ctx, spec)
	case PipVenv:
		return i.installPip(ctx, spec)
	}
	return fmt.Errorf("unknown install kind %q", spec.Kind)
}

func (i Installer) installGo(ctx context.Context, spec Spec) error {
	stage, err := os.MkdirTemp(ToolsDir(i.Root), ".staging-")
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
	if spec.SHA256 != "" {
		if err := gates.VerifyManagedArtifact(built, spec.SHA256); err != nil {
			return err
		}
	}
	if err := i.probe(ctx, built, spec); err != nil {
		return err
	}
	return os.Rename(built, filepath.Join(BinDir(i.Root), spec.Binary))
}

func (i Installer) installPip(ctx context.Context, spec Spec) (err error) {
	venv := filepath.Join(ToolsDir(i.Root), "venvs", spec.Tool)
	if err := os.RemoveAll(venv); err != nil {
		return err
	}
	link := filepath.Join(BinDir(i.Root), spec.Binary)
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
		result := i.runner().Run(ctx, process.Command{Executable: executable, Args: args, Label: "install " + spec.Tool, Dir: ToolsDir(i.Root), Timeout: installTimeout, Progress: i.Progress})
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
