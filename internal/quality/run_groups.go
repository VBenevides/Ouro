package quality

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const runGroupMinimumWidth = 3

var runGroupNamePattern = regexp.MustCompile(`^runs-([0-9]+)_([0-9]+)$`)

// renameRun moves one run directory. Tests replace it to inject failures.
var renameRun = os.Rename

// RunGroupOptions selects which completed runs move into group folders.
type RunGroupOptions struct {
	Size   int
	Keep   int
	DryRun bool
}

// RunGroupMove describes one run directory move. Paths are relative to the project root.
type RunGroupMove struct {
	RunID string
	From  string
	To    string
}

// RunGroupPlan lists the moves and the groups that were left alone.
type RunGroupPlan struct {
	Moves   []RunGroupMove
	Skipped []string
	Moved   int
}

func isRunGroupName(name string) bool {
	return runGroupNamePattern.MatchString(name)
}

func runGroupName(start, end int) string {
	width := len(strconv.Itoa(end))
	if width < runGroupMinimumWidth {
		width = runGroupMinimumWidth
	}
	return fmt.Sprintf("runs-%0*d_%0*d", width, start, width, end)
}

func runGroupEnd(name string) (int, bool) {
	match := runGroupNamePattern.FindStringSubmatch(name)
	if match == nil {
		return 0, false
	}
	end, err := strconv.Atoi(match[2])
	return end, err == nil
}

// runNumber returns the numeric prefix of a run ID, as AllocateRunID creates it.
func runNumber(runID string) (int, bool) {
	prefix := runID
	if separator := strings.IndexByte(prefix, '-'); separator >= 0 {
		prefix = prefix[:separator]
	}
	if prefix == "" || len(prefix) > 9 {
		return 0, false
	}
	for _, character := range prefix {
		if character < '0' || character > '9' {
			return 0, false
		}
	}
	number, err := strconv.Atoi(prefix)
	return number, err == nil && number > 0
}

func realDirectory(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

// runGroupNames lists the group folders directly under .ouro/runs.
func runGroupNames(runsRoot string) ([]string, error) {
	names, err := readDirectoryNames(runsRoot)
	if err != nil {
		return nil, err
	}
	var groups []string
	for _, name := range names {
		if isRunGroupName(name) && realDirectory(filepath.Join(runsRoot, name)) {
			groups = append(groups, name)
		}
	}
	sort.Strings(groups)
	return groups, nil
}

func readDirectoryNames(directory string) ([]string, error) {
	handle, err := os.Open(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names, readErr := handle.Readdirnames(qualityMaxHistoryEntries + 1)
	closeErr := handle.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if len(names) > qualityMaxHistoryEntries {
		return nil, fmt.Errorf("quality history exceeds %d entries", qualityMaxHistoryEntries)
	}
	return names, nil
}

// groupedRunDirectory finds a run inside a group folder. It returns an empty string when none holds the run.
func groupedRunDirectory(root, runID string) string {
	runsRoot := filepath.Join(root, qualityRunsRelativePath)
	groups, err := runGroupNames(runsRoot)
	if err != nil {
		return ""
	}
	for _, group := range groups {
		candidate := filepath.Join(runsRoot, group, runID)
		if realDirectory(candidate) {
			return candidate
		}
	}
	return ""
}

// groupedRunIDs lists every run that sits inside a group folder.
func groupedRunIDs(canonical string, budget *int) ([]string, error) {
	runsRoot := filepath.Join(canonical, qualityRunsRelativePath)
	groups, err := runGroupNames(runsRoot)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, group := range groups {
		names, err := readDirectoryNames(filepath.Join(runsRoot, group))
		if err != nil {
			return nil, err
		}
		*budget -= len(names)
		if *budget < 0 {
			return nil, fmt.Errorf("quality history exceeds %d entries", qualityMaxHistoryEntries)
		}
		for _, name := range names {
			if safeRunID(name) && realDirectory(filepath.Join(runsRoot, group, name)) {
				ids = append(ids, name)
			}
		}
	}
	return ids, nil
}

// highestGroupedRunNumber returns the largest run number that group folders cover.
func highestGroupedRunNumber(runsRoot string) int {
	groups, err := runGroupNames(runsRoot)
	if err != nil {
		return 0
	}
	highest := 0
	for _, group := range groups {
		if end, ok := runGroupEnd(group); ok && end > highest {
			highest = end
		}
	}
	return highest
}

// ResolveRunPath maps a stored ".ouro/runs/<id>/..." path to its current location.
// Stored result paths stay unchanged after grouping, so readers use this resolver.
func ResolveRunPath(root, stored string) (string, error) {
	canonical, err := canonicalRoot(root)
	if err != nil {
		return "", err
	}
	if !safeRelativePath(stored, false) {
		return "", fmt.Errorf("%w: stored run path is not a safe relative path", ErrInvalidRunResult)
	}
	prefix := qualityRunsRelativePath + "/"
	if !strings.HasPrefix(stored, prefix) {
		return "", fmt.Errorf("%w: stored run path is outside %s", ErrInvalidRunResult, qualityRunsRelativePath)
	}
	rest := strings.TrimPrefix(stored, prefix)
	runID, remainder, _ := strings.Cut(rest, "/")
	if !safeRunID(runID) {
		return "", fmt.Errorf("%w: stored run path has an unsafe run ID", ErrInvalidRunResult)
	}
	path := filepath.Join(QualityRunDirectory(canonical, runID), filepath.FromSlash(remainder))
	if err := verifyQualityRunPath(canonical, path); err != nil {
		return "", err
	}
	return path, nil
}

type groupedRunLocation struct {
	id    string
	group string // empty for a run at the root of .ouro/runs
}

// GroupRuns moves complete runs into runs-NNN_MMM folders. A group moves only when
// every number in its window exists, every member is complete, and none is among
// the newest Keep runs. Dry-run changes no file.
func GroupRuns(root string, options RunGroupOptions) (RunGroupPlan, error) {
	if options.Size < 1 {
		return RunGroupPlan{}, errors.New("run group size must be at least 1")
	}
	if options.Keep < 0 {
		return RunGroupPlan{}, errors.New("run group keep count must not be negative")
	}
	canonical, err := canonicalRoot(root)
	if err != nil {
		return RunGroupPlan{}, err
	}
	runsRoot := filepath.Join(canonical, qualityRunsRelativePath)
	if err := verifyQualityRunPath(canonical, runsRoot); err != nil {
		return RunGroupPlan{}, err
	}
	locations, err := collectRunLocations(runsRoot)
	if err != nil {
		return RunGroupPlan{}, err
	}
	plan, windows, err := planRunGroups(canonical, locations, options)
	if err != nil {
		return RunGroupPlan{}, err
	}
	if options.DryRun {
		return plan, nil
	}
	for _, window := range windows {
		if err := moveRunWindow(canonical, runsRoot, window, &plan); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

func collectRunLocations(runsRoot string) (map[int][]groupedRunLocation, error) {
	locations := map[int][]groupedRunLocation{}
	rootNames, err := readDirectoryNames(runsRoot)
	if err != nil {
		return nil, err
	}
	budget := qualityMaxHistoryEntries
	for _, name := range rootNames {
		if isRunGroupName(name) || !safeRunID(name) || !realDirectory(filepath.Join(runsRoot, name)) {
			continue
		}
		if number, ok := runNumber(name); ok {
			locations[number] = append(locations[number], groupedRunLocation{id: name})
		}
	}
	groups, err := runGroupNames(runsRoot)
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		names, err := readDirectoryNames(filepath.Join(runsRoot, group))
		if err != nil {
			return nil, err
		}
		if budget -= len(names); budget < 0 {
			return nil, fmt.Errorf("quality history exceeds %d entries", qualityMaxHistoryEntries)
		}
		for _, name := range names {
			if !safeRunID(name) || !realDirectory(filepath.Join(runsRoot, group, name)) {
				continue
			}
			if number, ok := runNumber(name); ok {
				locations[number] = append(locations[number], groupedRunLocation{id: name, group: group})
			}
		}
	}
	for number, found := range locations {
		if len(found) > 1 {
			return nil, fmt.Errorf("duplicate run number %03d: %s and %s; resolve the duplicate before grouping", number, describeRunLocation(found[0]), describeRunLocation(found[1]))
		}
	}
	return locations, nil
}

func describeRunLocation(location groupedRunLocation) string {
	if location.group == "" {
		return location.id
	}
	return location.group + "/" + location.id
}

type runWindow struct {
	name    string
	members []groupedRunLocation
}

func planRunGroups(canonical string, locations map[int][]groupedRunLocation, options RunGroupOptions) (RunGroupPlan, []runWindow, error) {
	var rootNumbers []int
	for number, found := range locations {
		if found[0].group == "" {
			rootNumbers = append(rootNumbers, number)
		}
	}
	sort.Ints(rootNumbers)
	kept := map[int]bool{}
	for index := len(rootNumbers) - 1; index >= 0 && len(kept) < options.Keep; index-- {
		kept[rootNumbers[index]] = true
	}
	windowIndexes := map[int]bool{}
	for _, number := range rootNumbers {
		if !kept[number] {
			windowIndexes[(number-1)/options.Size] = true
		}
	}
	indexes := make([]int, 0, len(windowIndexes))
	for index := range windowIndexes {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	var plan RunGroupPlan
	var windows []runWindow
	for _, index := range indexes {
		start := index*options.Size + 1
		end := start + options.Size - 1
		name := runGroupName(start, end)
		window, reason, err := checkRunWindow(canonical, locations, kept, name, start, end)
		if err != nil {
			return RunGroupPlan{}, nil, err
		}
		if reason != "" {
			plan.Skipped = append(plan.Skipped, fmt.Sprintf("%s: %s", name, reason))
			continue
		}
		for _, member := range window.members {
			plan.Moves = append(plan.Moves, RunGroupMove{
				RunID: member.id,
				From:  qualityRunsRelativePath + "/" + member.id,
				To:    qualityRunsRelativePath + "/" + name + "/" + member.id,
			})
		}
		windows = append(windows, window)
	}
	return plan, windows, nil
}

func checkRunWindow(canonical string, locations map[int][]groupedRunLocation, kept map[int]bool, name string, start, end int) (runWindow, string, error) {
	window := runWindow{name: name}
	for number := start; number <= end; number++ {
		found := locations[number]
		switch {
		case len(found) == 0:
			return runWindow{}, fmt.Sprintf("incomplete group, run %03d is missing", number), nil
		case kept[number]:
			return runWindow{}, fmt.Sprintf("run %s is among the newest runs", found[0].id), nil
		case found[0].group != "" && found[0].group != name:
			return runWindow{}, fmt.Sprintf("run %s already sits in %s", found[0].id, found[0].group), nil
		case found[0].group == name:
			continue
		}
		complete, err := IsRunComplete(canonical, found[0].id)
		if err != nil || !complete {
			return runWindow{}, fmt.Sprintf("run %s is not complete", found[0].id), nil
		}
		destination := filepath.Join(canonical, qualityRunsRelativePath, name, found[0].id)
		if _, err := os.Lstat(destination); err == nil {
			return runWindow{}, "", fmt.Errorf("destination %s already exists; stop and inspect it", filepath.ToSlash(filepath.Join(qualityRunsRelativePath, name, found[0].id)))
		} else if !errors.Is(err, os.ErrNotExist) {
			return runWindow{}, "", fmt.Errorf("inspect destination for run %s: %w", found[0].id, err)
		}
		window.members = append(window.members, found[0])
	}
	return window, "", nil
}

func moveRunWindow(canonical, runsRoot string, window runWindow, plan *RunGroupPlan) error {
	groupPath := filepath.Join(runsRoot, window.name)
	if err := verifyQualityRunPath(canonical, groupPath); err != nil {
		return err
	}
	if err := os.MkdirAll(groupPath, 0o700); err != nil {
		return fmt.Errorf("create run group %s: %w", window.name, err)
	}
	if err := verifyQualityRunPath(canonical, groupPath); err != nil {
		return err
	}
	for _, member := range window.members {
		source := filepath.Join(runsRoot, member.id)
		destination := filepath.Join(groupPath, member.id)
		if err := verifyQualityRunPath(canonical, source); err != nil {
			return err
		}
		if err := renameRun(source, destination); err != nil {
			return fmt.Errorf("move run %s into %s: %w; moved runs stay readable, run the command again after you fix the cause", member.id, window.name, err)
		}
		plan.Moved++
	}
	return nil
}
