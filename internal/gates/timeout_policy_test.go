package gates

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/VBenevides/Ouro/internal/config"
	"github.com/VBenevides/Ouro/internal/process"
)

type timeoutPolicyRunner struct {
	timeouts []time.Duration
	results  []process.Result
}

func (r *timeoutPolicyRunner) Run(_ context.Context, command process.Command) process.Result {
	r.timeouts = append(r.timeouts, command.Timeout)
	index := len(r.timeouts) - 1
	if index < len(r.results) {
		return r.results[index]
	}
	return process.Result{Status: process.StatusPass}
}

func TestRustTimeoutsUseExistingConfigurableCommandLimits(t *testing.T) {
	quality := config.QualityConfig{Timeouts: config.QualityTimeouts{Fast: "2s", Deep: "3s", Strict: "4s"}}
	for _, level := range []string{"fast", "deep", "strict"} {
		configured, err := FromConfig(level, t.TempDir(), config.GateList{Commands: []config.GateConfig{
			{Name: "rust-cold", Command: []string{"cargo", "test"}},
			{Name: "rust-warm", Command: []string{"cargo", "test"}, Timeout: "1s"},
		}}, quality)
		if err != nil {
			t.Fatal(err)
		}
		runner := &timeoutPolicyRunner{}
		(Executor{Runner: runner}).Run(context.Background(), t.TempDir(), configured, false)
		want := quality.TimeoutForLevel(level)
		if len(runner.timeouts) != 2 || runner.timeouts[0] != want || runner.timeouts[1] != time.Second {
			t.Fatalf("%s timeouts = %v, want [%s 1s]", level, runner.timeouts, want)
		}
	}
}

func TestTimeoutReportNamesGateAndCommandWithoutSuccessfulResult(t *testing.T) {
	runner := &timeoutPolicyRunner{results: []process.Result{{Status: process.StatusTimeout, ExitCode: -1, Err: "process timed out"}}}
	gate := Gate{Name: "rust-test", Language: "rust", Command: []string{"cargo", "test"}, Timeout: 1500 * time.Millisecond, Required: true}
	result := (Executor{Runner: runner}).Run(context.Background(), t.TempDir(), []Gate{gate}, false)[0]
	for _, want := range []string{"process timed out", `command "cargo"`, "1.5s", "rust-test"} {
		if !strings.Contains(result.Detail, want) {
			t.Fatalf("timeout detail missing %q: %q", want, result.Detail)
		}
	}
	if result.Status != Error || result.Passed() {
		t.Fatalf("timeout was accepted: %+v", result)
	}
}

func TestPreparationFailureDoesNotProduceSuccessfulTestResult(t *testing.T) {
	runner := &timeoutPolicyRunner{results: []process.Result{{Status: process.StatusFail, ExitCode: 101, Err: "dependency build failed"}}}
	result := (Executor{Runner: runner}).Run(context.Background(), t.TempDir(), []Gate{{Name: "rust-test", Language: "rust", Command: []string{"cargo", "test"}, Required: true}}, false)[0]
	if result.Status != Fail || result.Passed() || !strings.Contains(result.Detail, "dependency build failed") {
		t.Fatalf("preparation failure result = %+v", result)
	}
}

func TestStalledCargoProcessIsBoundedAndCancellationIsNotTimeout(t *testing.T) {
	stalled := Gate{Name: "rust-stalled", Language: "rust", Command: []string{"sh", "-c", "sleep 30"}, Timeout: 100 * time.Millisecond}
	started := time.Now()
	result := (Executor{}).Run(context.Background(), t.TempDir(), []Gate{stalled}, false)[0]
	if result.Status != Error || !strings.Contains(result.Detail, "process timed out") || time.Since(started) > 5*time.Second {
		t.Fatalf("stalled gate was not bounded: %+v after %s", result, time.Since(started))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancelled := make(chan Result, 1)
	go func() {
		cancelled <- (Executor{}).Run(ctx, t.TempDir(), []Gate{{Name: "rust-cancel", Language: "rust", Command: []string{"sh", "-c", "sleep 30"}, Timeout: time.Minute}}, false)[0]
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case result := <-cancelled:
		if result.Status != Cancelled || strings.Contains(result.Detail, "timed out") {
			t.Fatalf("cancellation reported as timeout: %+v", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal(fmt.Sprint("cancellation did not stop the process group"))
	}
}
