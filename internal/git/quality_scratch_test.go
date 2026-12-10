package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

func TestQualityScratchDirectory(t *testing.T) {
	for _, mode := range []string{"default", "absolute", "relative"} {
		t.Run(mode, func(t *testing.T) {
			root := mirrorFixture(t)
			scratch := t.TempDir()
			configured := scratch
			if mode == "default" {
				configured = ""
				scratch = os.TempDir()
			}
			if mode == "relative" {
				configured = "scratch"
				scratch = filepath.Join(root, configured)
				if err := os.Mkdir(scratch, 0700); err != nil {
					t.Fatal(err)
				}
			}
			m, err := NewQualityMirrorIn(context.Background(), root, configured)
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Dir(m.Root) != scratch {
				t.Fatalf("mirror=%s scratch=%s", m.Root, scratch)
			}
			if err := m.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(m.Root); !os.IsNotExist(err) {
				t.Fatalf("mirror remains: %v", err)
			}
		})
	}
}
func TestQualityScratchCreationFailures(t *testing.T) {
	root := mirrorFixture(t)
	scratch := t.TempDir()
	for _, cause := range []error{syscall.EROFS, syscall.ENOSPC, os.ErrPermission} {
		_, err := newQualityMirrorIn(context.Background(), root, scratch, func(string, string) (string, error) { return "", cause })
		if !errors.Is(err, cause) || !strings.Contains(err.Error(), "quality.scratch_dir") || !strings.Contains(err.Error(), scratch) {
			t.Fatalf("error=%v", err)
		}
	}
	_, err := NewQualityMirrorIn(context.Background(), root, filepath.Join(scratch, "missing"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing directory: %v", err)
	}
	entries, err := os.ReadDir(scratch)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial mirrors=%v error=%v", entries, err)
	}
}
func TestQualityScratchCancellationRemovesPartialMirror(t *testing.T) {
	root := mirrorFixture(t)
	scratch := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := newQualityMirrorIn(ctx, root, scratch, func(dir, pattern string) (string, error) { p, e := os.MkdirTemp(dir, pattern); cancel(); return p, e })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(scratch)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial mirrors=%v error=%v", entries, err)
	}
}
func TestQualityScratchConcurrentMirrors(t *testing.T) {
	root := mirrorFixture(t)
	scratch := t.TempDir()
	var wg sync.WaitGroup
	paths := make(chan string, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := NewQualityMirrorIn(context.Background(), root, scratch)
			if err != nil {
				errs <- err
				return
			}
			paths <- m.Root
		}()
	}
	wg.Wait()
	close(paths)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	seen := map[string]bool{}
	for p := range paths {
		if seen[p] {
			t.Fatal("duplicate mirror")
		}
		seen[p] = true
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 2 {
		t.Fatal(seen)
	}
}
