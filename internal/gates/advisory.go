package gates

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/VBenevides/Ouro/internal/config"
	"github.com/VBenevides/Ouro/internal/process"
)

const advisoryDatabasePath = ".ouro/quality/advisory-db"

type advisoryState struct {
	database string
	err      string
}

func isCargoAudit(gate Gate) bool {
	return len(gate.Command) >= 2 && filepath.Base(gate.Command[0]) == "cargo" && gate.Command[1] == "audit"
}

func hasCommandFlag(command []string, name string) bool {
	for _, argument := range command {
		if argument == name || strings.HasPrefix(argument, name+"=") {
			return true
		}
	}
	return false
}

// managedAdvisoryGate reports whether Ouro owns the advisory database arguments.
// An explicit --db remains under user control.
func managedAdvisoryGate(gate Gate) bool {
	return isCargoAudit(gate) && !hasCommandFlag(gate.Command, "--db")
}

// prepareAdvisoryDatabase fetches one database before all managed audit gates.
// A command that already contains --no-fetch must find an existing database.
func (e Executor) prepareAdvisoryDatabase(ctx context.Context, root string, selected []Gate) *advisoryState {
	var audits []Gate
	for _, gate := range selected {
		if managedAdvisoryGate(gate) {
			audits = append(audits, gate)
		}
	}
	if len(audits) == 0 {
		return nil
	}
	state := &advisoryState{database: filepath.Join(root, filepath.FromSlash(advisoryDatabasePath))}
	if err := os.MkdirAll(filepath.Dir(state.database), 0o700); err != nil {
		state.err = fmt.Sprintf("advisory database preparation failed: create %q: %v", filepath.Dir(state.database), err)
		return state
	}
	offline := false
	for _, gate := range audits {
		offline = offline || hasCommandFlag(gate.Command, "--no-fetch")
	}
	if offline {
		if info, err := os.Stat(state.database); err != nil || !info.IsDir() {
			state.err = fmt.Sprintf("advisory database is missing at %q and --no-fetch forbids fetching", state.database)
		}
		return state
	}
	runner := e.Runner
	if runner == nil {
		runner = process.OSRunner{}
	}
	dir := root
	if e.WorkRoot != "" {
		dir = e.WorkRoot
	}
	executable, err := process.ExpandConfiguredPath(audits[0].Command[0], dir)
	if err != nil {
		state.err = "advisory database preparation failed: resolve configured path: " + redact(err.Error())
		return state
	}
	timeout := audits[0].Timeout
	if timeout <= 0 {
		timeout = (config.QualityConfig{}).TimeoutForLevel(audits[0].Level)
	}
	result := runner.Run(ctx, process.Command{Executable: executable, Args: []string{"audit", "--db", state.database, "update-db"}, Label: "advisory database update", Dir: dir, Environment: gateEnvironment(nil), ClearEnv: true, Timeout: timeout, Progress: e.Progress})
	if result.Status != process.StatusPass {
		detail := result.Err
		if detail == "" {
			detail = strings.TrimSpace(string(result.Stderr))
		}
		if detail == "" {
			detail = string(result.Status)
		}
		state.err = "advisory database preparation failed: " + redact(detail)
		if result.Status == process.StatusCancelled {
			state.err = "advisory database preparation cancelled"
		}
	}
	return state
}

// advisoryLockfile returns the nearest Cargo.lock from the component directory
// up to the project root. A component without a lock otherwise fails with
// "Couldn't load Cargo.lock" even when the workspace root has one.
func advisoryLockfile(root, dir string) string {
	root, dir = filepath.Clean(root), filepath.Clean(dir)
	relative, err := filepath.Rel(root, dir)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return ""
	}
	for current := dir; ; current = filepath.Dir(current) {
		lockfile := filepath.Join(current, "Cargo.lock")
		if info, err := os.Stat(lockfile); err == nil && !info.IsDir() {
			return lockfile
		}
		if current == root {
			return ""
		}
	}
}

func advisoryCommandArguments(arguments []string, database, root, dir string) []string {
	if len(arguments) == 0 || arguments[0] != "audit" {
		return arguments
	}
	result := []string{"audit", "--db", database}
	if !hasCommandFlag(arguments, "--no-fetch") {
		result = append(result, "--no-fetch")
	}
	result = append(result, arguments[1:]...)
	if !hasCommandFlag(arguments, "--file") {
		if lockfile := advisoryLockfile(root, dir); lockfile != "" {
			result = append(result, "--file", lockfile)
		}
	}
	return result
}
