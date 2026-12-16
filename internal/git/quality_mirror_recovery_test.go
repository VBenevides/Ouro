package git

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func writeOwnerRecord(t *testing.T, scratch, name, project string, pid int, start string) string {
	t.Helper()
	root := filepath.Join(scratch, name)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "payload"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(qualityMirrorOwner{Version: qualityOwnerVersion, PID: pid, Start: start, Project: qualityProjectIdentity(project), Mirror: name})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(qualityOwnerPath(root), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func endedPID(t *testing.T) int {
	t.Helper()
	command := exec.Command("true")
	if err := command.Run(); err != nil {
		t.Fatal(err)
	}
	return command.Process.Pid
}

func TestQualityMirrorNormalCloseRemovesOwnerRecord(t *testing.T) {
	root, scratch := mirrorFixture(t), t.TempDir()
	mirror, err := NewQualityMirrorIn(context.Background(), root, scratch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(qualityOwnerPath(mirror.Root)); err != nil {
		t.Fatalf("owner record missing: %v", err)
	}
	if err := mirror.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(scratch)
	if err != nil || len(entries) != 0 {
		t.Fatalf("mirror artifacts remain: %v %v", entries, err)
	}
}

func TestQualityMirrorFailureRemovesOwnedMirrorAndOwnerRecord(t *testing.T) {
	root, scratch := mirrorFixture(t), t.TempDir()
	if err := os.WriteFile(filepath.Join(scratch, "ouro-inputs-existing.owner"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := newQualityMirrorIn(context.Background(), root, scratch, func(dir, pattern string) (string, error) {
		path, err := os.MkdirTemp(dir, pattern)
		if err == nil {
			err = os.WriteFile(qualityOwnerPath(path), []byte("blocked"), 0o600)
		}
		return path, err
	})
	if err == nil || !strings.Contains(err.Error(), "record quality mirror owner") {
		t.Fatalf("owner failure was not visible: %v", err)
	}
	entries, readErr := os.ReadDir(scratch)
	if readErr != nil || len(entries) != 1 || entries[0].Name() != "ouro-inputs-existing.owner" {
		t.Fatalf("failed creation left artifacts: %v %v", entries, readErr)
	}
}

func TestQualityMirrorHelperProcess(t *testing.T) {
	if os.Getenv("OURO_MIRROR_HELPER") != "1" {
		return
	}
	mirror, err := NewQualityMirrorIn(context.Background(), os.Getenv("OURO_MIRROR_SOURCE"), os.Getenv("OURO_MIRROR_SCRATCH"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("OURO_MIRROR_READY"), []byte(mirror.Root), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Hour)
}

func TestRecoverQualityMirrorsAfterForcedTermination(t *testing.T) {
	source, scratch := mirrorFixture(t), t.TempDir()
	ready := filepath.Join(t.TempDir(), "ready")
	command := exec.Command(os.Args[0], "-test.run=^TestQualityMirrorHelperProcess$")
	command.Env = append(os.Environ(), "OURO_MIRROR_HELPER=1", "OURO_MIRROR_SOURCE="+source, "OURO_MIRROR_SCRATCH="+scratch, "OURO_MIRROR_READY="+ready)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	var mirrorRoot string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if data, err := os.ReadFile(ready); err == nil {
			mirrorRoot = string(data)
			break
		}
	}
	if mirrorRoot == "" {
		_ = command.Process.Kill()
		t.Fatal("helper did not create a mirror")
	}
	if report, err := RecoverQualityMirrors(source, scratch); err != nil || len(report.Removed) != 0 {
		t.Fatalf("live owner lost its mirror: %+v %v", report, err)
	}
	if err := command.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	report, err := RecoverQualityMirrors(source, scratch)
	if err != nil || len(report.Failures) != 0 || len(report.Removed) != 1 || report.Removed[0] != mirrorRoot || report.BytesFreed <= 0 {
		t.Fatalf("forced termination was not recovered: %+v %v", report, err)
	}
	if again, err := RecoverQualityMirrors(source, scratch); err != nil || len(again.Removed) != 0 || again.BytesFreed != 0 {
		t.Fatalf("repeat recovery changed state: %+v %v", again, err)
	}
}

func TestRecoverQualityMirrorsProtectsUnknownLiveAndForeignEntries(t *testing.T) {
	source, other, scratch := mirrorFixture(t), mirrorFixture(t), t.TempDir()
	if report, err := RecoverQualityMirrors(source, scratch); err != nil || len(report.Removed) != 0 {
		t.Fatalf("empty recovery: %+v %v", report, err)
	}
	if report, err := RecoverQualityMirrors(source, filepath.Join(scratch, "missing")); err != nil || len(report.Removed) != 0 {
		t.Fatalf("missing scratch recovery: %+v %v", report, err)
	}
	unknown := filepath.Join(scratch, "ouro-inputs-unknown")
	live := writeOwnerRecord(t, scratch, "ouro-inputs-live", source, os.Getpid(), processStartIdentity(os.Getpid()))
	foreign := writeOwnerRecord(t, scratch, "ouro-inputs-foreign", other, endedPID(t), "")
	invalid := writeOwnerRecord(t, scratch, "ouro-inputs-invalid", source, endedPID(t), "")
	if err := os.WriteFile(qualityOwnerPath(invalid), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(source, ".ouro", "quality", "target", "cache")
	for _, path := range []string{unknown, filepath.Dir(cache)} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(cache, []byte("cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := RecoverQualityMirrors(source, scratch)
	if err != nil || len(report.Removed) != 0 || len(report.Failures) != 0 {
		t.Fatalf("protected entries were changed: %+v %v", report, err)
	}
	for _, path := range []string{unknown, live, foreign, invalid, cache} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("protected path removed: %s: %v", path, err)
		}
	}
}

func TestRecoverQualityMirrorsDoesNotFollowSymbolicLinks(t *testing.T) {
	source, scratch, outside := mirrorFixture(t), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	name := "ouro-inputs-link"
	root := filepath.Join(scratch, name)
	if err := os.Symlink(outside, root); err != nil {
		t.Fatal(err)
	}
	owner := qualityMirrorOwner{Version: qualityOwnerVersion, PID: endedPID(t), Project: qualityProjectIdentity(source), Mirror: name}
	data, _ := json.Marshal(owner)
	if err := os.WriteFile(qualityOwnerPath(root), data, 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := RecoverQualityMirrors(source, scratch)
	if err != nil || len(report.Removed) != 0 || len(report.Failures) != 1 {
		t.Fatalf("symbolic link was not rejected visibly: %+v %v", report, err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatalf("symbolic link target changed: %v", err)
	}
	realOwner := filepath.Join(scratch, "ouro-inputs-owner-link")
	if err := os.Symlink(filepath.Join(outside, "keep"), qualityOwnerPath(realOwner)); err != nil {
		t.Fatal(err)
	}
	if report, err := RecoverQualityMirrors(source, scratch); err != nil || len(report.Removed) != 0 {
		t.Fatalf("owner symbolic link was accepted: %+v %v", report, err)
	}
}

func TestRecoverQualityMirrorsRejectsReusedProcessIdentity(t *testing.T) {
	start := processStartIdentity(os.Getpid())
	if start == "" {
		t.Skip("process start identity is unavailable")
	}
	source, scratch := mirrorFixture(t), t.TempDir()
	root := writeOwnerRecord(t, scratch, "ouro-inputs-reused", source, os.Getpid(), start+"0")
	report, err := RecoverQualityMirrors(source, scratch)
	if err != nil || len(report.Removed) != 1 || report.Removed[0] != root {
		t.Fatalf("reused process ID was not proven stale: %+v %v", report, err)
	}
	live := writeOwnerRecord(t, scratch, "ouro-inputs-live-process", source, os.Getpid(), "")
	if report, err := RecoverQualityMirrors(source, scratch); err != nil || len(report.Removed) != 0 {
		t.Fatalf("live process without identity lost mirror: %+v %v", report, err)
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverQualityMirrorsReportsDeletionFailureAndRetries(t *testing.T) {
	source, scratch := mirrorFixture(t), t.TempDir()
	root := writeOwnerRecord(t, scratch, "ouro-inputs-retry", source, endedPID(t), "")
	original := removeQualityMirror
	defer func() { removeQualityMirror = original }()
	removeQualityMirror = func(string) error { return os.ErrPermission }
	report, err := RecoverQualityMirrors(source, scratch)
	if err != nil || len(report.Removed) != 0 || len(report.Failures) != 1 || !errors.Is(report.Failures[0], os.ErrPermission) {
		t.Fatalf("deletion failure was hidden: %+v %v", report, err)
	}
	if _, err := os.Stat(qualityOwnerPath(root)); err != nil {
		t.Fatalf("owner record was lost before cleanup finished: %v", err)
	}
	removeQualityMirror = original
	report, err = RecoverQualityMirrors(source, scratch)
	if err != nil || len(report.Removed) != 1 || report.BytesFreed != 5 {
		t.Fatalf("retry failed: %+v %v", report, err)
	}
}

func TestRecoverQualityMirrorsIsSafeDuringConcurrentStarts(t *testing.T) {
	source, scratch := mirrorFixture(t), t.TempDir()
	var wg sync.WaitGroup
	mirrors := make(chan *QualityMirror, 4)
	errorsChannel := make(chan error, 8)
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			mirror, err := NewQualityMirrorIn(context.Background(), source, scratch)
			if err != nil {
				errorsChannel <- err
				return
			}
			mirrors <- mirror
		}()
		go func() {
			defer wg.Done()
			if report, err := RecoverQualityMirrors(source, scratch); err != nil || len(report.Removed) != 0 || len(report.Failures) != 0 {
				errorsChannel <- errors.New("recovery changed a live mirror: " + strconv.Itoa(len(report.Removed)))
			}
		}()
	}
	wg.Wait()
	close(mirrors)
	close(errorsChannel)
	for err := range errorsChannel {
		t.Error(err)
	}
	for mirror := range mirrors {
		if _, err := os.Stat(filepath.Join(mirror.Root, "src", "app.py")); err != nil {
			t.Errorf("live mirror lost input: %v", err)
		}
		_ = mirror.Close()
	}
}
