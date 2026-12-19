package gates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/VBenevides/Ouro/internal/config"
	"github.com/VBenevides/Ouro/internal/findings"
	ouroGit "github.com/VBenevides/Ouro/internal/git"
	"github.com/VBenevides/Ouro/internal/process"
)

type Status string

const (
	Pass      Status = "PASS"
	Fail      Status = "FAIL"
	Error     Status = "ERROR"
	Skipped   Status = "SKIPPED"
	Cancelled Status = "CANCELLED"
)

type Gate struct {
	Name           string
	Level          string
	Category       string
	Command        []string
	Required       bool
	Timeout        time.Duration
	Mode           string
	Dir            string
	Environment    map[string]string
	DeclaredInputs map[string]string
	Tool           string
	Language       string
	Profile        string
	ProfileVersion string
	ComponentRoot  string
}

type Result struct {
	Name            string      `json:"name"`
	Level           string      `json:"level"`
	Category        string      `json:"category"`
	Status          Status      `json:"status"`
	Required        bool        `json:"required"`
	Detail          string      `json:"detail,omitempty"`
	Command         []string    `json:"command,omitempty"`
	StartedAt       time.Time   `json:"started_at"`
	FinishedAt      time.Time   `json:"finished_at"`
	InputHash       string      `json:"input_hash"`
	ProjectSnapshot string      `json:"project_snapshot"`
	Tool            string      `json:"tool,omitempty"`
	ToolVersion     string      `json:"tool_version,omitempty"`
	Language        string      `json:"language,omitempty"`
	Profile         string      `json:"profile,omitempty"`
	ProfileVersion  string      `json:"profile_version,omitempty"`
	ComponentRoot   string      `json:"component_root,omitempty"`
	Stdout          string      `json:"stdout,omitempty"`
	Stderr          string      `json:"stderr,omitempty"`
	ExitCode        int         `json:"exit_code"`
	OutputTruncated bool        `json:"output_truncated"`
	OutputLogs      []OutputLog `json:"output_logs,omitempty"`
	Fresh           bool        `json:"fresh"`
	Stale           bool        `json:"-"`
}

type Executor struct {
	Runner   process.Runner
	Progress io.Writer
	// WorkRoot is a filtered copy of root. Gates execute there, while snapshots
	// and identities still describe root.
	WorkRoot string
	// LogDir is a run-scoped directory under root/.ouro/runs.
	LogDir string
	// MaxParallel bounds active gates. Zero keeps legacy concurrency except for Rust.
	MaxParallel int
	// ProjectSnapshot reuses one project input hash for every gate in this Run.
	// Set it only when root cannot change for the duration of the call, because
	// a stale value marks results fresh against the wrong inputs.
	ProjectSnapshot string
	advisory        *advisoryState
}

func (e Executor) Run(ctx context.Context, root string, gates []Gate, parallel bool, declaredOutputs ...string) []Result {
	if ctx == nil {
		ctx = context.Background()
	}
	results := make([]Result, len(gates))
	e.advisory = e.prepareAdvisoryDatabase(ctx, root, gates)
	limit := e.MaxParallel
	if limit <= 0 {
		limit = len(gates)
		for _, gate := range gates {
			if gate.Language == "rust" {
				limit = 1
				break
			}
		}
	}
	if parallel && limit > 1 {
		var wg sync.WaitGroup
		queue := make(chan int)
		for worker := 0; worker < limit && worker < len(gates); worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range queue {
					results[i] = e.run(ctx, root, gates[i], declaredOutputs)
				}
			}()
		}
		for i := range gates {
			queue <- i
		}
		close(queue)
		wg.Wait()
	} else {
		for i := range gates {
			results[i] = e.run(ctx, root, gates[i], declaredOutputs)
		}
	}
	return results
}

func (e Executor) run(ctx context.Context, root string, gate Gate, declaredOutputs []string) Result {
	started := time.Now().UTC()
	result := Result{Name: gate.Name, Level: gate.Level, Category: gate.Category, Required: gate.Required, Command: append([]string(nil), gate.Command...), StartedAt: started, ExitCode: -1, Tool: gate.Tool, Language: gate.Language, Profile: gate.Profile, ProfileVersion: gate.ProfileVersion, ComponentRoot: gate.ComponentRoot}
	finish := func() Result { result.FinishedAt = time.Now().UTC(); return result }
	if ctx.Err() != nil {
		result.Status, result.Detail = Cancelled, "process cancelled before gate start"
		return finish()
	}
	if err := validateGateExecution(gate); err != "" {
		result.Status, result.Detail, result.Fresh = Error, err, false
		return finish()
	}
	sourceDir := gateWorkingDirectory(root, "", gate)
	local, err := process.LocalNodeTool(root, sourceDir, gate.Command[0])
	if err != nil {
		result.Status, result.Detail = Error, "resolve local tool: "+err.Error()
		return finish()
	}
	if local != "" {
		gate.Command = append([]string(nil), gate.Command...)
		gate.Command[0] = local
	}
	projectSnapshot := e.ProjectSnapshot
	if projectSnapshot == "" {
		projectSnapshot, err = snapshotHash(root, declaredOutputs...)
		if err != nil {
			result.Status, result.Detail = Error, "quality input snapshot failed: "+err.Error()
			return finish()
		}
	}
	result.ProjectSnapshot = projectSnapshot
	result.InputHash, err = EffectiveInputHash(root, gate, result.ProjectSnapshot)
	if err != nil {
		result.Status, result.Detail = Error, "quality input identity failed: "+err.Error()
		return finish()
	}
	result.Fresh = true
	runner := e.Runner
	if runner == nil {
		runner = process.OSRunner{}
	}
	dir := gateWorkingDirectory(root, e.WorkRoot, gate)
	if gate.Timeout <= 0 {
		gate.Timeout = (config.QualityConfig{}).TimeoutForLevel(gate.Level)
	}
	environment := gateEnvironment(gate.Environment)
	if err := prepareCargoTarget(root, gate, environment); err != nil {
		result.Status, result.Detail = Error, redactGateOutput(err.Error(), gate)
		return finish()
	}
	expansionRoot := root
	if e.WorkRoot != "" {
		expansionRoot = e.WorkRoot
	}
	expanded, err := expandGateCommand(gate, expansionRoot)
	if err != nil {
		result.Status, result.Detail = Error, "resolve configured path: "+redactGateOutput(err.Error(), gate)
		return finish()
	}
	command := process.Command{Executable: expanded[0], Args: expanded[1:], Label: "gate " + gate.Name, Dir: dir, Environment: environment, ClearEnv: true, Timeout: gate.Timeout, Progress: e.Progress}
	if managedAdvisoryGate(gate) && e.advisory != nil {
		if e.advisory.err != "" {
			result.Status, result.Detail = Error, e.advisory.err
			if strings.Contains(e.advisory.err, "cancelled") {
				result.Status = Cancelled
			}
			return finish()
		}
		advisoryRoot := root
		if e.WorkRoot != "" {
			advisoryRoot = e.WorkRoot
		}
		command.Args = advisoryCommandArguments(command.Args, e.advisory.database, advisoryRoot, dir)
	}
	if local != "" && e.WorkRoot != "" {
		relative, _ := filepath.Rel(root, local)
		command.Executable = filepath.Join(e.WorkRoot, relative)
	}
	result.Command = append([]string{command.Executable}, command.Args...)
	outputs, logErr := openGateLogs(e.LogDir, root, gate, &command)
	processResult := runner.Run(ctx, command)
	result.ExitCode = processResult.ExitCode
	result.Stdout = redactGateOutput(string(processResult.Stdout), gate)
	result.Stderr = redactGateOutput(string(processResult.Stderr), gate)
	result.OutputTruncated = processResult.StdoutTruncated || processResult.StderrTruncated
	result.Detail = redactGateOutput(processResult.Err, gate)
	result.Status, result.Detail = classifyGateResult(processResult, gate)
	if processResult.Status == process.StatusTimeout {
		result.Detail = redactGateOutput(fmt.Sprintf("process timed out: command %q exceeded the configured %s limit for gate %s", filepath.Base(command.Executable), gate.Timeout, gate.Name), gate)
	}
	finishGateLogs(outputs, processResult, &result, logErr)
	return finish()
}

func gateWorkingDirectory(root, workRoot string, gate Gate) string {
	if workRoot == "" {
		workRoot = root
	}
	dir := gate.Dir
	if relative, err := filepath.Rel(root, dir); dir != "" && err == nil && isWithinPath(relative) {
		dir = filepath.Join(workRoot, relative)
	}
	if dir != "" {
		return dir
	}
	if gate.ComponentRoot == "" || gate.ComponentRoot == "." {
		return workRoot
	}
	if !filepath.IsAbs(gate.ComponentRoot) {
		return filepath.Join(workRoot, gate.ComponentRoot)
	}
	dir = gate.ComponentRoot
	if relative, err := filepath.Rel(root, dir); err == nil && isWithinPath(relative) {
		dir = filepath.Join(workRoot, relative)
	}
	return dir
}

func validateGateExecution(gate Gate) string {
	if strings.TrimSpace(gate.Name) == "" {
		return "gate name is required"
	}
	if len(gate.Command) == 0 || strings.TrimSpace(gate.Command[0]) == "" {
		return "gate command is required"
	}
	return ""
}

func classifyGateResult(result process.Result, gate Gate) (Status, string) {
	if result.Status == process.StatusPass {
		if gate.Mode == "no-output" && (len(result.Stdout) > 0 || len(result.Stderr) > 0) {
			return Fail, "command produced output"
		}
		return Pass, "command completed successfully"
	}
	if result.Status == process.StatusUnavailable {
		executable := "the required executable"
		if len(gate.Command) > 0 {
			executable = filepath.Base(gate.Command[0])
		}
		return Skipped, "gate executable unavailable: " + redactGateOutput(result.Err, gate) + fmt.Sprintf(". Install %s, make it available on PATH or at the configured path, then run Ouro quality again.", executable)
	}
	if result.Status == process.StatusCancelled {
		return Cancelled, "process cancelled"
	}
	if result.Status == process.StatusFail {
		return Fail, redactGateOutput(result.Err, gate)
	}
	return Error, redactGateOutput(result.Err, gate)
}

func (r Result) Passed() bool { return r.Status == Pass && r.Fresh && !r.Stale }

func AnyRequiredFailure(results []Result) bool {
	for _, result := range results {
		if result.Required && !result.Passed() {
			return true
		}
	}
	return false
}

// resolveLocalCommand swaps in a component-local Node tool when one exists, without mutating gate.
func resolveLocalCommand(root string, gate Gate) ([]string, error) {
	if len(gate.Command) == 0 {
		return gate.Command, nil
	}
	local, err := process.LocalNodeTool(root, gateWorkingDirectory(root, "", gate), gate.Command[0])
	if err != nil || local == "" {
		return gate.Command, err
	}
	command := append([]string(nil), gate.Command...)
	command[0] = local
	return command, nil
}

// fingerprintSensitive copies values, replacing those whose key names a secret with a fingerprint.
func fingerprintSensitive(values map[string]string) map[string]string {
	result := make(map[string]string, len(values))
	for key, value := range values {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "secret") || strings.Contains(lower, "token") || strings.Contains(lower, "password") {
			result[key] = fingerprint(value)
		} else {
			result[key] = value
		}
	}
	return result
}

func EffectiveInputHash(root string, gate Gate, projectSnapshot string) (string, error) {
	if strings.TrimSpace(projectSnapshot) == "" {
		return "", errors.New("project snapshot hash is required")
	}
	command, err := resolveLocalCommand(root, gate)
	if err != nil {
		return "", err
	}
	gate.Command = command
	type input struct {
		ProjectSnapshot string            `json:"project_snapshot"`
		Name            string            `json:"name"`
		Level           string            `json:"level"`
		Category        string            `json:"category"`
		Command         []string          `json:"command"`
		Required        bool              `json:"required"`
		Timeout         time.Duration     `json:"timeout"`
		Mode            string            `json:"mode"`
		Dir             string            `json:"dir"`
		Environment     map[string]string `json:"environment"`
		DeclaredInputs  map[string]string `json:"declared_inputs"`
		Tool            string            `json:"tool"`
		Language        string            `json:"language"`
		Profile         string            `json:"profile"`
		ProfileVersion  string            `json:"profile_version"`
		ComponentRoot   string            `json:"component_root"`
		ToolIdentity    string            `json:"tool_identity"`
	}
	declared := fingerprintSensitive(gate.DeclaredInputs)
	env := fingerprintSensitive(gate.Environment)
	timeout := gate.Timeout
	if timeout <= 0 {
		timeout = (config.QualityConfig{}).TimeoutForLevel(gate.Level)
	}
	data, err := json.Marshal(input{projectSnapshot, gate.Name, gate.Level, gate.Category, gate.Command, gate.Required, timeout, gate.Mode, gate.Dir, env, declared, gate.Tool, gate.Language, gate.Profile, gate.ProfileVersion, gate.ComponentRoot, toolIdentity(gate)})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func toolIdentity(gate Gate) string {
	if len(gate.Command) == 0 {
		return "missing"
	}
	if value := gate.DeclaredInputs["tool_version"]; value != "" {
		return gate.Command[0] + "@" + value
	}
	path, err := exec.LookPath(gate.Command[0])
	if err != nil {
		return gate.Command[0] + "@missing"
	}
	info, err := os.Stat(path)
	if err != nil {
		return path + "@unreadable"
	}
	return fmt.Sprintf("%s@%d:%d", path, info.Size(), info.ModTime().UnixNano())
}

func FromConfig(level string, root string, list config.GateList, quality config.QualityConfig) ([]Gate, error) {
	result := make([]Gate, 0, len(list.Commands))
	for _, item := range list.Commands {
		command := append([]string(nil), item.Command...)
		if len(command) == 0 && item.Run != "" {
			command = strings.Fields(item.Run)
		}
		required := true
		if item.Required != nil {
			required = *item.Required
		}
		timeout := quality.TimeoutForLevel(level)
		var err error
		if item.Timeout != "" {
			timeout, err = time.ParseDuration(item.Timeout)
			if err != nil {
				return nil, fmt.Errorf("gate %q timeout: %w", item.Name, err)
			}
			if timeout <= 0 {
				return nil, fmt.Errorf("gate %q timeout must be positive", item.Name)
			}
		}
		result = append(result, Gate{Name: item.Name, Level: level, Category: item.Category, Command: command, Required: required, Timeout: timeout, Mode: item.Mode, Dir: root})
	}
	return result, nil
}

func snapshotHash(root string, declaredOutputs ...string) (string, error) {
	snapshot, err := ouroGit.SnapshotQualityInputs(root, declaredOutputs...)
	if err != nil {
		return "", err
	}
	return snapshot.Hash, nil
}

func gateEnvironment(overrides map[string]string) map[string]string {
	environment := make(map[string]string, len(overrides)+13)
	for key, value := range overrides {
		environment[key] = value
	}
	for _, key := range []string{
		"PATH", "HOME", "TMPDIR", "XDG_CACHE_HOME", "GOCACHE", "GOMODCACHE", "GOPATH", "GOROOT",
		"LANG", "LC_ALL", "LC_CTYPE", "SSL_CERT_FILE", "SSL_CERT_DIR",
	} {
		if _, exists := environment[key]; !exists {
			if value := os.Getenv(key); value != "" {
				environment[key] = value
			}
		}
	}
	return environment
}

func classifyProcessFailure(result process.Result) Status {
	switch result.Status {
	case process.StatusUnavailable:
		return Skipped
	case process.StatusCancelled:
		return Cancelled
	default:
		return Error
	}
}

func redact(value string) string {
	return findings.Redact(value)
}

func redactGateOutput(value string, gate Gate) string {
	for _, secret := range gate.Environment {
		if secret == "" {
			continue
		}
		value = strings.ReplaceAll(value, secret, "[REDACTED]")
	}
	return redact(value)
}

func fingerprint(value string) string {
	sum := sha256.Sum256([]byte(value))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func Sort(results []Result) {
	sort.SliceStable(results, func(i, j int) bool { return results[i].Name < results[j].Name })
}

func Existing(path string) bool {
	if filepath.IsAbs(path) {
		_, err := os.Stat(path)
		return err == nil
	}
	return false
}

// expandGateCommand expands the executable and any cargo audit --file value.
// root is the directory where the gate runs, so ${ROOT} stays inside a mirror.
func expandGateCommand(gate Gate, root string) ([]string, error) {
	command := append([]string(nil), gate.Command...)
	executable, err := process.ExpandConfiguredPath(command[0], root)
	if err != nil {
		return nil, err
	}
	command[0] = executable
	if !isCargoAudit(gate) {
		return command, nil
	}
	for i := 1; i < len(command); i++ {
		switch {
		case command[i] == "--file" && i+1 < len(command):
			if command[i+1], err = process.ExpandConfiguredPath(command[i+1], root); err != nil {
				return nil, err
			}
			i++
		case strings.HasPrefix(command[i], "--file="):
			value, err := process.ExpandConfiguredPath(strings.TrimPrefix(command[i], "--file="), root)
			if err != nil {
				return nil, err
			}
			command[i] = "--file=" + value
		}
	}
	return command, nil
}
