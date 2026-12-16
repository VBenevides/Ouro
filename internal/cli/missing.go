package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/VBenevides/Ouro/internal/config"
	"github.com/VBenevides/Ouro/internal/process"
	"github.com/VBenevides/Ouro/internal/provision"
	qualityplan "github.com/VBenevides/Ouro/internal/quality"
)

// exitMissingTools is the exit code for a run that needs tools the machine lacks.
// Code 1 means a gate failed and code 2 means a usage error.
const exitMissingTools = 10

var (
	// qualityLookup and installRunner let tests replace the machine and network.
	qualityLookup func(string) (string, error)
	installRunner process.Runner
	probeRunner   process.Runner
	installClient *http.Client
	lookupSpec    = provision.Lookup
)

type missingTool struct {
	Name  string
	Gates []string
}

// useManagedTools adds the Ouro tools directories to the end of PATH. A tool on the
// caller PATH wins. Planning and gates then find tools that --install-missing
// installed earlier, in ~/.ouro/tools or in the project .ouro/tools.
func useManagedTools(root string) {
	current := os.Getenv("PATH")
	present := map[string]bool{}
	for _, entry := range filepath.SplitList(current) {
		present[entry] = true
	}
	for _, dir := range provision.SearchDirs(root) {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() || present[dir] {
			continue
		}
		current += string(os.PathListSeparator) + dir
	}
	_ = os.Setenv("PATH", current)
}

func missingTools(plan qualityplan.Plan) []missingTool {
	byTool := map[string]*missingTool{}
	for _, gate := range plan.Gates {
		if gate.Applicability != qualityplan.Applicable || gate.Readiness != qualityplan.Missing {
			continue
		}
		name := missingToolName(gate)
		entry := byTool[name]
		if entry == nil {
			entry = &missingTool{Name: name}
			byTool[name] = entry
		}
		entry.Gates = append(entry.Gates, gate.Name)
	}
	result := make([]missingTool, 0, len(byTool))
	for _, entry := range byTool {
		sort.Strings(entry.Gates)
		result = append(result, *entry)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func missingToolName(gate qualityplan.GatePlan) string {
	switch gate.Name {
	case "codeql":
		return "codeql"
	case "sonar":
		return "sonar-scanner"
	}
	return gate.Tool.Name
}

func planForMissing(root string, cfg config.Config, stage string, items []string) (qualityplan.Plan, error) {
	plan, err := qualityplan.BuildPlan(context.Background(), qualityplan.PlanOptions{Root: root, Config: cfg, Profile: stage, Runner: probeRunner, LookupExecutable: qualityLookup})
	if err == nil {
		plan, err = qualityplan.SelectItems(plan, items)
	}
	return plan, err
}

func reportMissing(root string, errOut io.Writer, missing []missingTool, installing bool) {
	names := make([]string, 0, len(missing))
	for _, tool := range missing {
		names = append(names, fmt.Sprintf("%s (%s)", tool.Name, strings.Join(tool.Gates, ", ")))
	}
	_, _ = fmt.Fprintf(errOut, "ouro quality: missing tools: %s\n", strings.Join(names, "; "))
	for _, tool := range missing {
		if _, ok := lookupSpec(tool.Name); ok && !installing {
			_, _ = fmt.Fprintf(errOut, "  %s: --install-missing installs it into %s\n", tool.Name, provision.ToolsDir(provision.InstallDir(root, "")))
		} else {
			_, _ = fmt.Fprintf(errOut, "  %s: %s\n", tool.Name, provision.Guidance(tool.Name))
		}
	}
	_, _ = fmt.Fprintln(errOut, "Run with --skip-missing to run the gates that can run, or with --install-missing to install the tools that Ouro can install.")
}

// resolveMissing returns the exit code to stop with, or -1 to run the gates.
func resolveMissing(root string, cfg config.Config, stage string, items []string, skip, install bool, out, errOut io.Writer) int {
	plan, err := planForMissing(root, cfg, stage, items)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "ouro quality: %v\n", err)
		return 1
	}
	missing := missingTools(plan)
	if len(missing) == 0 || skip {
		return -1
	}
	if !install {
		reportMissing(root, errOut, missing, false)
		return exitMissingTools
	}
	specs := make([]provision.Spec, 0, len(missing))
	for _, tool := range missing {
		if spec, ok := lookupSpec(tool.Name); ok {
			specs = append(specs, spec)
		}
	}
	ctx, stop := qualitySignalContext()
	defer stop()
	lookup := qualityLookup
	if lookup == nil {
		lookup = exec.LookPath
	}
	if err := (provision.Installer{Root: root, Runner: installRunner, Lookup: lookup, Progress: out, Client: installClient}).Install(ctx, specs); err != nil {
		_, _ = fmt.Fprintf(errOut, "ouro quality: %v\nNo gate ran.\n", err)
		return 1
	}
	useManagedTools(root)
	plan, err = planForMissing(root, cfg, stage, items)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "ouro quality: %v\n", err)
		return 1
	}
	if remaining := missingTools(plan); len(remaining) > 0 {
		reportMissing(root, errOut, remaining, true)
		return exitMissingTools
	}
	return -1
}
