package gates

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/VBenevides/Ouro/internal/process"
)

type advisoryRunner struct {
	mu       sync.Mutex
	commands [][]string
	home     []string
	fetch    process.Result
}

func (r *advisoryRunner) Run(_ context.Context, command process.Command) process.Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.commands = append(r.commands, append([]string{command.Executable}, command.Args...))
	r.home = append(r.home, command.Environment["HOME"])
	if len(command.Args) > 3 && command.Args[3] == "update-db" {
		if r.fetch.Status != "" {
			return r.fetch
		}
		if database := command.Args[2]; database != "" {
			_ = os.MkdirAll(database, 0o700)
		}
	}
	return process.Result{Status: process.StatusPass}
}

func auditGate(name string, arguments ...string) Gate {
	return Gate{Name: name, Language: "rust", Command: append([]string{"cargo", "audit"}, arguments...), Timeout: 1}
}

func fetchCount(commands [][]string) int {
	count := 0
	for _, command := range commands {
		if len(command) > 4 && command[4] == "update-db" {
			count++
		}
	}
	return count
}

func TestAdvisoryDatabaseUpdatesOncePerComponentSet(t *testing.T) {
	for _, tc := range []struct {
		name  string
		gates []Gate
		want  int
	}{{"empty", nil, 0}, {"one", []Gate{auditGate("one")}, 1}, {"many", []Gate{auditGate("a"), auditGate("b"), auditGate("c")}, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			root, runner := t.TempDir(), &advisoryRunner{}
			results := (Executor{Runner: runner, MaxParallel: 2}).Run(context.Background(), root, tc.gates, true)
			if fetchCount(runner.commands) != tc.want || len(results) != len(tc.gates) {
				t.Fatalf("commands=%v results=%+v", runner.commands, results)
			}
			database := filepath.Join(root, ".ouro", "quality", "advisory-db")
			for _, command := range runner.commands {
				if len(command) > 3 && command[len(command)-1] != "update-db" && (command[2] != "--db" || command[3] != database || !strings.Contains(strings.Join(command, " "), "--no-fetch")) {
					t.Fatalf("audit does not use shared database: %v", command)
				}
			}
		})
	}
}

func TestAdvisoryDatabaseDoesNotUseHomeAndKeepsExplicitDatabase(t *testing.T) {
	root, runner := t.TempDir(), &advisoryRunner{}
	t.Setenv("HOME", filepath.Join(t.TempDir(), "read-only-home"))
	(Executor{Runner: runner}).Run(context.Background(), root, []Gate{auditGate("managed")}, false)
	for _, command := range runner.commands {
		if strings.Contains(strings.Join(command, " "), ".cargo") {
			t.Fatalf("command used cargo home: %v", command)
		}
	}
	explicit := &advisoryRunner{}
	(Executor{Runner: explicit}).Run(context.Background(), root, []Gate{auditGate("explicit", "--db", "/custom/db")}, false)
	if len(explicit.commands) != 1 || strings.Join(explicit.commands[0], " ") != "cargo audit --db /custom/db" {
		t.Fatalf("explicit database changed: %v", explicit.commands)
	}
}

func TestAdvisoryOfflineMissingAndFetchFailuresAreExplicit(t *testing.T) {
	root := t.TempDir()
	offline := &advisoryRunner{}
	result := (Executor{Runner: offline}).Run(context.Background(), root, []Gate{auditGate("offline", "--no-fetch")}, false)[0]
	if result.Status != Error || !strings.Contains(result.Detail, "--no-fetch forbids fetching") || len(offline.commands) != 0 {
		t.Fatalf("offline missing result=%+v commands=%v", result, offline.commands)
	}
	if err := os.MkdirAll(filepath.Join(root, ".ouro", "quality", "advisory-db"), 0o700); err != nil {
		t.Fatal(err)
	}
	offline = &advisoryRunner{}
	result = (Executor{Runner: offline}).Run(context.Background(), root, []Gate{auditGate("offline", "--no-fetch")}, false)[0]
	if result.Status != Pass || fetchCount(offline.commands) != 0 {
		t.Fatalf("offline existing result=%+v commands=%v", result, offline.commands)
	}
	failing := &advisoryRunner{fetch: process.Result{Status: process.StatusFail, Err: "token=secret network unavailable"}}
	results := (Executor{Runner: failing}).Run(context.Background(), t.TempDir(), []Gate{auditGate("a"), auditGate("b")}, true)
	for _, result := range results {
		if result.Status != Error || !strings.Contains(result.Detail, "advisory database preparation failed") || strings.Contains(result.Detail, "secret") {
			t.Fatalf("fetch failure result=%+v", result)
		}
	}
	if fetchCount(failing.commands) != 1 || len(failing.commands) != 1 {
		t.Fatalf("failed fetch repeated or ran audits: %v", failing.commands)
	}
}

func TestAdvisoryUsesNearestWorkspaceLockfile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Cargo.lock"), []byte("version = 4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	component := filepath.Join(root, "crates", "one")
	if err := os.MkdirAll(component, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &advisoryRunner{}
	gate := auditGate("managed")
	gate.Dir = component
	(Executor{Runner: runner}).Run(context.Background(), root, []Gate{gate}, false)
	if len(runner.commands) != 2 {
		t.Fatalf("commands=%v", runner.commands)
	}
	got := strings.Join(runner.commands[1], " ")
	want := filepath.Join(root, "Cargo.lock")
	if !strings.Contains(got, "--file "+want) {
		t.Fatalf("audit did not use workspace lockfile: %v", runner.commands[1])
	}
}

func TestAdvisoryConcurrentRunsAndCancellationUseSeparateProjects(t *testing.T) {
	runner := &advisoryRunner{}
	var wg sync.WaitGroup
	for range 2 {
		root := t.TempDir()
		wg.Add(1)
		go func() {
			defer wg.Done()
			(Executor{Runner: runner, MaxParallel: 2}).Run(context.Background(), root, []Gate{auditGate("a"), auditGate("b")}, true)
		}()
	}
	wg.Wait()
	if fetchCount(runner.commands) != 2 {
		t.Fatalf("concurrent projects should fetch once each: %v", runner.commands)
	}
	cancelled := &advisoryRunner{fetch: process.Result{Status: process.StatusCancelled, Err: "process cancelled"}}
	root := t.TempDir()
	result := (Executor{Runner: cancelled}).Run(context.Background(), root, []Gate{auditGate("a")}, false)[0]
	if result.Status != Cancelled || !strings.Contains(result.Detail, "cancelled") || len(cancelled.commands) != 1 {
		t.Fatalf("cancelled result=%+v commands=%v", result, cancelled.commands)
	}
}
