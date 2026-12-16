package gates

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/VBenevides/Ouro/internal/process"
)

type concurrencyRunner struct {
	mu                  sync.Mutex
	active, peak, calls int
	entered             chan struct{}
	release             chan struct{}
	cancel              context.CancelFunc
}

func (r *concurrencyRunner) Run(ctx context.Context, c process.Command) process.Result {
	r.mu.Lock()
	r.active++
	r.calls++
	if r.active > r.peak {
		r.peak = r.active
	}
	r.mu.Unlock()
	if r.entered != nil {
		r.entered <- struct{}{}
		<-r.release
	}
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Lock()
	r.active--
	r.mu.Unlock()
	return process.Result{Status: process.StatusFail, ExitCode: 1}
}

func TestGateConcurrencyLimit(t *testing.T) {
	for _, n := range []int{0, 1, 5} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			runner := &concurrencyRunner{entered: make(chan struct{}, 5), release: make(chan struct{})}
			selected := make([]Gate, n)
			for i := range selected {
				selected[i] = Gate{Name: fmt.Sprint(i), Command: []string{"check"}}
			}
			done := make(chan []Result, 1)
			root := t.TempDir()
			go func() {
				done <- (Executor{Runner: runner, MaxParallel: 2}).Run(context.Background(), root, selected, true)
			}()
			expected := n
			if expected > 2 {
				expected = 2
			}
			for i := 0; i < expected; i++ {
				<-runner.entered
			}
			close(runner.release)
			results := <-done
			if runner.peak > 2 || runner.calls != n || len(results) != n {
				t.Fatalf("peak=%d calls=%d results=%d", runner.peak, runner.calls, len(results))
			}
			for _, result := range results {
				if result.Status != Fail {
					t.Fatalf("result=%+v", result)
				}
			}
		})
	}
}
func TestGateSerialDefaultsAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		parallel bool
		limit    int
		language string
		cancel   bool
	}{
		{"serial", false, 3, "", false}, {"limit one", true, 1, "", false}, {"Rust default", true, 0, "rust", false}, {"cancel queue", true, 1, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := &concurrencyRunner{}
			if tc.cancel {
				r.cancel = cancel
			}
			selected := []Gate{{Name: "first", Command: []string{"check"}, Language: tc.language}, {Name: "second", Command: []string{"check"}, Language: tc.language}}
			results := (Executor{Runner: r, MaxParallel: tc.limit}).Run(ctx, t.TempDir(), selected, tc.parallel)
			want := 2
			if tc.cancel {
				want = 1
				if results[1].Status != Cancelled {
					t.Fatal(results)
				}
			}
			if r.calls != want || r.peak != 1 || results[0].Name != "first" || results[1].Name != "second" {
				t.Fatalf("calls=%d peak=%d results=%+v", r.calls, r.peak, results)
			}
		})
	}
}
func TestCargoBuildJobsRequiresExplicitOverride(t *testing.T) {
	t.Setenv("CARGO_BUILD_JOBS", "9")
	if _, ok := gateEnvironment(nil)["CARGO_BUILD_JOBS"]; ok {
		t.Fatal("inherited Cargo variable")
	}
	if gateEnvironment(map[string]string{"CARGO_BUILD_JOBS": "2"})["CARGO_BUILD_JOBS"] != "2" {
		t.Fatal("lost explicit override")
	}
}
