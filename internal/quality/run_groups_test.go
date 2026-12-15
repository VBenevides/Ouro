package quality

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func groupFixture(t *testing.T, root string, numbers []int, incomplete ...int) {
	t.Helper()
	started := time.Now().UTC().Add(-24 * time.Hour)
	open := map[int]bool{}
	for _, number := range incomplete {
		open[number] = true
	}
	for _, number := range numbers {
		retentionFixture(t, root, fmt.Sprintf("%03d-quality", number), started.Add(time.Duration(number)*time.Minute), !open[number])
	}
}

func sequence(from, to int) []int {
	var numbers []int
	for number := from; number <= to; number++ {
		numbers = append(numbers, number)
	}
	return numbers
}

func rootRunNames(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, qualityRunsRelativePath))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestGroupRunsMovesCompleteGroupsAndKeepsNewestTwo(t *testing.T) {
	root := t.TempDir()
	groupFixture(t, root, sequence(1, 12))
	plan, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Moved != 10 || len(plan.Moves) != 10 {
		t.Fatalf("moved %d runs, plan %+v", plan.Moved, plan.Moves)
	}
	want := []string{"011-quality", "012-quality", "runs-001_005", "runs-006_010"}
	if got := rootRunNames(t, root); !reflect.DeepEqual(got, want) {
		t.Fatalf("root entries = %v; want %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(root, ".ouro/runs/runs-001_005/003-quality/result.json")); err != nil {
		t.Fatal(err)
	}
}

func TestGroupRunsEmptySingleAndPartialHistoryMoveNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		numbers []int
	}{{"empty", nil}, {"single", []int{1}}, {"partial", sequence(1, 6)}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			groupFixture(t, root, tc.numbers)
			before := rootRunNames(t, root)
			plan, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2})
			if err != nil || len(plan.Moves) != 0 || plan.Moved != 0 {
				t.Fatalf("plan %+v, error %v", plan, err)
			}
			if after := rootRunNames(t, root); !reflect.DeepEqual(before, after) {
				t.Fatalf("entries changed: %v -> %v", before, after)
			}
		})
	}
}

func TestGroupRunsMovesIncompleteDirectoriesAndPreservesContents(t *testing.T) {
	root := t.TempDir()
	groupFixture(t, root, sequence(1, 12), 3, 11, 12)
	original := filepath.Join(root, ".ouro/runs/003-quality")
	files := map[string][]byte{}
	for _, name := range []string{".reserved", "started.json", "artifacts/coverage.out"} {
		data, err := os.ReadFile(filepath.Join(original, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	plan, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2})
	if err != nil || plan.Moved != 10 {
		t.Fatalf("plan %+v, error %v", plan, err)
	}
	moved := filepath.Join(root, ".ouro/runs/runs-001_005/003-quality")
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(moved, name))
		if err != nil || string(got) != string(want) {
			t.Fatalf("file %s changed: %v", name, err)
		}
	}
	if _, err := os.Stat(original); !os.IsNotExist(err) {
		t.Fatalf("original directory still exists: %v", err)
	}
	complete, err := IsRunComplete(root, "003-quality")
	if err != nil || complete {
		t.Fatalf("moved run must remain incomplete: %t, %v", complete, err)
	}
	for _, id := range []string{"011-quality", "012-quality"} {
		if _, err := os.Stat(filepath.Join(root, ".ouro/runs", id, "started.json")); err != nil {
			t.Fatalf("newest incomplete run moved: %v", err)
		}
	}
}

func TestGroupRunsSkipsGroupWithNewestMember(t *testing.T) {
	root := t.TempDir()
	groupFixture(t, root, sequence(1, 10))
	plan, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2})
	if err != nil || plan.Moved != 5 {
		t.Fatalf("plan %+v, error %v", plan, err)
	}
}

func TestGroupRunsNamedRunsFollowNumericPrefix(t *testing.T) {
	root := t.TempDir()
	started := time.Now().UTC().Add(-time.Hour)
	for number, name := range []string{"001-alpha", "002-fix.beta", "003-x", "004-y", "005-z", "006-keep", "007-keep"} {
		retentionFixture(t, root, name, started.Add(time.Duration(number)*time.Minute), true)
	}
	plan, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2})
	if err != nil || plan.Moved != 5 {
		t.Fatalf("plan %+v, error %v", plan, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".ouro/runs/runs-001_005/002-fix.beta/result.json")); err != nil {
		t.Fatal(err)
	}
}

func TestGroupRunsStopsOnDuplicatePrefixAndDestinationCollision(t *testing.T) {
	root := t.TempDir()
	started := time.Now().UTC().Add(-time.Hour)
	for index, name := range []string{"001-a", "002-a", "002-b", "003-a", "004-a", "005-a", "006-a", "007-a"} {
		retentionFixture(t, root, name, started.Add(time.Duration(index)*time.Minute), true)
	}
	before := rootRunNames(t, root)
	if _, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2}); err == nil || !strings.Contains(err.Error(), "duplicate run number 002") {
		t.Fatalf("duplicate prefix error = %v", err)
	}
	if !reflect.DeepEqual(before, rootRunNames(t, root)) {
		t.Fatal("duplicate prefix changed the history")
	}

	root = t.TempDir()
	groupFixture(t, root, sequence(1, 7))
	if err := os.MkdirAll(filepath.Join(root, ".ouro/runs/runs-001_005/002-quality"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2}); err == nil || !strings.Contains(err.Error(), "duplicate run number 002") {
		t.Fatalf("collision error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".ouro/runs/001-quality/result.json")); err != nil {
		t.Fatalf("collision moved a run: %v", err)
	}
}

func TestGroupRunsRepeatedCallAndDryRunChangeNothing(t *testing.T) {
	root := t.TempDir()
	groupFixture(t, root, sequence(1, 12))
	before := rootRunNames(t, root)
	dry, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2, DryRun: true})
	if err != nil || len(dry.Moves) != 10 || dry.Moved != 0 {
		t.Fatalf("dry-run plan %+v, error %v", dry, err)
	}
	if !reflect.DeepEqual(before, rootRunNames(t, root)) {
		t.Fatal("dry-run changed files")
	}
	if _, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2}); err != nil {
		t.Fatal(err)
	}
	after := rootRunNames(t, root)
	again, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2})
	if err != nil || len(again.Moves) != 0 || again.Moved != 0 {
		t.Fatalf("repeated plan %+v, error %v", again, err)
	}
	if !reflect.DeepEqual(after, rootRunNames(t, root)) {
		t.Fatal("repeated call changed files")
	}
}

func TestGroupRunsRejectsInvalidOptions(t *testing.T) {
	root := t.TempDir()
	for _, options := range []RunGroupOptions{{Size: 0, Keep: 2}, {Size: -1, Keep: 2}, {Size: 10, Keep: -1}} {
		if _, err := GroupRuns(root, options); err == nil {
			t.Fatalf("options %+v were accepted", options)
		}
	}
	if _, err := GroupRuns(root, RunGroupOptions{Size: 1, Keep: 0}); err != nil {
		t.Fatalf("smallest valid options failed: %v", err)
	}
}

func TestRunGroupNamesKeepConsistentWidthBeyond999(t *testing.T) {
	for _, tc := range []struct {
		start, end int
		want       string
	}{{1, 10, "runs-001_010"}, {991, 1000, "runs-0991_1000"}, {1001, 1010, "runs-1001_1010"}, {99991, 100000, "runs-099991_100000"}} {
		if got := runGroupName(tc.start, tc.end); got != tc.want {
			t.Fatalf("runGroupName(%d,%d) = %q; want %q", tc.start, tc.end, got, tc.want)
		}
		if !isRunGroupName(tc.want) {
			t.Fatalf("%q was not recognized as a group", tc.want)
		}
	}
	root := t.TempDir()
	started := time.Now().UTC().Add(-time.Hour)
	for index, number := range []int{1001, 1002, 1003, 1004, 1005} {
		retentionFixture(t, root, fmt.Sprintf("%d-quality", number), started.Add(time.Duration(index)*time.Minute), true)
	}
	plan, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 1})
	if err != nil || len(plan.Moves) != 0 || len(plan.Skipped) == 0 {
		t.Fatalf("plan %+v, error %v", plan, err)
	}
}

func TestGroupRunsInterruptedMoveLosesNoRunAndRetryFinishes(t *testing.T) {
	for _, failure := range []error{errors.New("injected interruption"), os.ErrPermission} {
		root := t.TempDir()
		groupFixture(t, root, sequence(1, 7))
		original := renameRun
		calls := 0
		renameRun = func(from, to string) error {
			calls++
			if calls == 3 {
				return failure
			}
			return os.Rename(from, to)
		}
		plan, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2})
		renameRun = original
		if err == nil || plan.Moved != 2 {
			t.Fatalf("plan %+v, error %v", plan, err)
		}
		for number := 1; number <= 7; number++ {
			if _, loadErr := LoadRunResult(root, fmt.Sprintf("%03d-quality", number)); loadErr != nil {
				t.Fatalf("run %d unreadable after interruption: %v", number, loadErr)
			}
		}
		if _, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2}); err != nil {
			t.Fatal(err)
		}
		if got, want := rootRunNames(t, root), []string{"006-quality", "007-quality", "runs-001_005"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("after retry: %v; want %v", got, want)
		}
	}
}

func TestGroupRunsConcurrentAllocationNeverReusesNumbers(t *testing.T) {
	root := t.TempDir()
	groupFixture(t, root, sequence(1, 7))
	if _, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 0}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ids := map[string]bool{}
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := AllocateRunID(root, "quality")
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if ids[id] {
				t.Errorf("duplicate allocation %s", id)
			}
			ids[id] = true
		}()
	}
	wg.Wait()
	for id := range ids {
		number, ok := runNumber(id)
		if !ok || number <= 7 {
			t.Fatalf("allocated %s reuses a grouped or existing number", id)
		}
	}
	// Even when every root run moved into groups, the next number follows them.
	empty := t.TempDir()
	groupFixture(t, empty, sequence(1, 5))
	if _, err := GroupRuns(empty, RunGroupOptions{Size: 5, Keep: 0}); err != nil {
		t.Fatal(err)
	}
	id, err := AllocateRunID(empty, "quality")
	if err != nil || !strings.HasPrefix(id, "006-") {
		t.Fatalf("next run after grouping = %q, %v", id, err)
	}
}

func TestGroupedRunsKeepStoredPathsFindingDeltasAndRetention(t *testing.T) {
	root := t.TempDir()
	groupFixture(t, root, sequence(1, 7))
	before, err := LoadRunResult(root, "002-quality")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2}); err != nil {
		t.Fatal(err)
	}
	after, err := LoadRunResult(root, "002-quality")
	if err != nil || !reflect.DeepEqual(before.Summary.FindingDeltas, after.Summary.FindingDeltas) || before.RunID != after.RunID {
		t.Fatalf("result changed after grouping: %+v, %v", after.Summary, err)
	}
	resolved, err := ResolveRunPath(root, ".ouro/runs/002-quality/artifacts/coverage.out")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(resolved); err != nil || !strings.Contains(filepath.ToSlash(resolved), "runs-001_005/002-quality/") {
		t.Fatalf("stored path resolved to %q: %v", resolved, err)
	}
	for _, bad := range []string{"../escape", ".ouro/runs/../x", "other/002-quality/x", "/abs/path"} {
		if _, err := ResolveRunPath(root, bad); err == nil {
			t.Fatalf("path %q was accepted", bad)
		}
	}
	latest, found, err := LoadLatestRunResult(root, "")
	if err != nil || !found || latest.RunID != "007-quality" {
		t.Fatalf("latest run = %q, %t, %v", latest.RunID, found, err)
	}
	if err := ReserveRunID(root, "003-quality"); err == nil {
		t.Fatal("a grouped run ID was reserved again")
	}
	// The retention window still counts grouped runs and prunes them in place.
	if err := PruneRunArtifacts(root, "007-quality", 3); err != nil {
		t.Fatal(err)
	}
	assertPrunedRun(t, root, "001-quality")
	if _, err := os.Stat(filepath.Join(QualityRunDirectory(root, "005-quality"), "artifacts", "coverage.out")); err != nil {
		t.Fatalf("retained grouped run lost artifacts: %v", err)
	}
}

func TestGroupRunsStopsWhenDestinationNameIsOccupied(t *testing.T) {
	root := t.TempDir()
	groupFixture(t, root, sequence(1, 7))
	group := filepath.Join(root, ".ouro/runs/runs-001_005")
	if err := os.MkdirAll(group, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(group, "002-quality"), []byte("occupied"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := GroupRuns(root, RunGroupOptions{Size: 5, Keep: 2})
	if err == nil || !strings.Contains(err.Error(), "destination") || plan.Moved != 0 {
		t.Fatalf("plan %+v, error %v", plan, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".ouro/runs/001-quality/result.json")); err != nil {
		t.Fatalf("a run moved despite the collision: %v", err)
	}
}
