package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/VBenevides/Ouro/internal/process"
)

// QualityMirror is a private working copy of non-ignored quality inputs.
// Installed node_modules are copied separately as runtime prerequisites, not
// source inputs, and never synchronised back. Other ignored files remain absent.
// Changes made to source inputs by gates are synchronised back with Sync.
type QualityMirror struct {
	Root   string
	source string
	files  map[string]bool
}

func NewQualityMirror(ctx context.Context, source string) (*QualityMirror, error) {
	return NewQualityMirrorIn(ctx, source, "")
}

// NewQualityMirrorIn uses scratchDir, relative to source when not absolute.
// An empty scratchDir uses the operating system temporary directory.
func NewQualityMirrorIn(ctx context.Context, source, scratchDir string) (*QualityMirror, error) {
	return newQualityMirrorIn(ctx, source, scratchDir, os.MkdirTemp)
}

func newQualityMirrorIn(ctx context.Context, source, scratchDir string, mkdirTemp func(string, string) (string, error)) (*QualityMirror, error) {
	source, err := filepath.Abs(source)
	if err != nil {
		return nil, err
	}
	files, err := QualityFiles(ctx, source)
	if err != nil {
		return nil, err
	}
	if scratchDir == "" {
		scratchDir = os.TempDir()
	} else if !filepath.IsAbs(scratchDir) {
		scratchDir = filepath.Join(source, scratchDir)
	}
	root, err := mkdirTemp(scratchDir, "ouro-inputs-")
	if err != nil {
		return nil, fmt.Errorf("create quality input mirror in %q (set quality.scratch_dir to a writable directory): %w", scratchDir, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, os.RemoveAll(root))
	}
	if err := writeQualityOwner(root, source); err != nil {
		return nil, errors.Join(fmt.Errorf("record quality mirror owner: %w", err), os.RemoveAll(root), os.Remove(qualityOwnerPath(root)))
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, os.RemoveAll(root), os.Remove(qualityOwnerPath(root)))
	}
	mirror := &QualityMirror{Root: root, source: source, files: make(map[string]bool, len(files))}
	for _, relative := range files {
		if err := ctx.Err(); err != nil {
			return nil, errors.Join(err, mirror.Close())
		}
		if err := mirror.copyIn(relative); err != nil {
			return nil, errors.Join(fmt.Errorf("mirror quality input %q: %w", relative, err), mirror.Close())
		}
		mirror.files[relative] = true
	}
	if err := mirror.copyNodeDependencies(ctx); err != nil {
		return nil, errors.Join(err, mirror.Close())
	}
	return mirror, nil
}

func (m *QualityMirror) Close() error {
	removeErr := os.RemoveAll(m.Root)
	ownerErr := os.Remove(qualityOwnerPath(m.Root))
	if errors.Is(ownerErr, fs.ErrNotExist) {
		ownerErr = nil
	}
	return errors.Join(removeErr, ownerErr)
}

func (m *QualityMirror) copyIn(relative string) error {
	from, to := filepath.Join(m.source, filepath.FromSlash(relative)), filepath.Join(m.Root, filepath.FromSlash(relative))
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(from)
		if err != nil {
			return err
		}
		resolved := filepath.Clean(filepath.Join(filepath.Dir(relative), target))
		if filepath.IsAbs(target) || !fs.ValidPath(filepath.ToSlash(resolved)) {
			return nil // Links leaving the input boundary are not mirrored.
		}
		return os.Symlink(target, to)
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	return copyFile(from, to, info.Mode().Perm(), info.ModTime())
}

func copyFile(from, to string, mode os.FileMode, modified time.Time) error {
	if err := writeFileFrom(from, to, mode); err != nil {
		return err
	}
	return os.Chtimes(to, modified, modified)
}

// writeFileFrom streams from into to so mirroring a large input or dependency
// file does not hold its whole contents in memory.
func writeFileFrom(from, to string, mode os.FileMode) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	destination, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(destination, source); err != nil {
		return errors.Join(err, destination.Close())
	}
	return destination.Close()
}

// Sync copies gate-made edits back to the project. Existing inputs are updated
// when their content changed; new files are copied only when Git does not
// ignore them, so tool caches never leave the mirror.
func (m *QualityMirror) Sync(ctx context.Context) error {
	var created []string
	err := filepath.WalkDir(m.Root, func(path string, entry fs.DirEntry, walkErr error) error {
		if entry != nil && entry.IsDir() && entry.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if walkErr != nil || entry.IsDir() || !entry.Type().IsRegular() {
			return walkErr
		}
		relative, err := filepath.Rel(m.Root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if !m.files[relative] {
			if !qualityRuntimePath(relative) {
				created = append(created, relative)
			}
			return nil
		}
		return m.copyBack(relative)
	})
	if err != nil {
		return fmt.Errorf("synchronise quality inputs: %w", err)
	}
	if len(created) == 0 {
		return nil
	}
	ignored, err := m.ignored(ctx, created)
	if err != nil {
		return err
	}
	for _, relative := range created {
		if ignored[relative] {
			continue
		}
		if err := m.copyBack(relative); err != nil {
			return fmt.Errorf("synchronise new quality input %q: %w", relative, err)
		}
		m.files[relative] = true
	}
	return nil
}

func (m *QualityMirror) copyBack(relative string) error {
	from, to := filepath.Join(m.Root, filepath.FromSlash(relative)), filepath.Join(m.source, filepath.FromSlash(relative))
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	changed, err := fileContentsDiffer(from, to, info.Size())
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return writeFileFrom(from, to, info.Mode().Perm())
}

// fileContentsDiffer reports whether the mirrored input differs from its source
// file. A missing or non-regular destination differs. Both files are compared in
// fixed-size chunks so write-back does not buffer either one.
func fileContentsDiffer(from, to string, size int64) (bool, error) {
	current, err := os.Stat(to)
	if err != nil {
		return true, nil
	}
	if !current.Mode().IsRegular() || current.Size() != size {
		return true, nil
	}
	source, err := os.Open(from)
	if err != nil {
		return false, err
	}
	defer func() { _ = source.Close() }()
	target, err := os.Open(to)
	if err != nil {
		return false, err
	}
	defer func() { _ = target.Close() }()
	sourceBuffer := make([]byte, 32*1024)
	targetBuffer := make([]byte, 32*1024)
	for {
		sourceBytes, sourceErr := io.ReadFull(source, sourceBuffer)
		targetBytes, targetErr := io.ReadFull(target, targetBuffer)
		if sourceBytes != targetBytes || !bytes.Equal(sourceBuffer[:sourceBytes], targetBuffer[:targetBytes]) {
			return true, nil
		}
		if sourceErr == io.EOF || sourceErr == io.ErrUnexpectedEOF {
			return false, nil
		}
		if sourceErr != nil {
			return false, sourceErr
		}
		if targetErr != nil {
			return false, targetErr
		}
	}
}

func (m *QualityMirror) ignored(ctx context.Context, paths []string) (map[string]bool, error) {
	result := (process.OSRunner{}).Run(ctx, process.Command{Executable: "git", Args: []string{"check-ignore", "--no-index", "--stdin", "-z"}, Dir: m.source, Stdin: []byte(strings.Join(paths, "\x00") + "\x00"), Timeout: time.Minute})
	switch {
	case result.Status == process.StatusUnavailable || strings.Contains(string(result.Stderr), "not a git repository"):
		return map[string]bool{}, nil
	case result.ExitCode != 0 && result.ExitCode != 1:
		return nil, fmt.Errorf("filter new quality inputs: %s", processSummary(result))
	}
	ignored := make(map[string]bool)
	for _, path := range strings.Split(string(result.Stdout), "\x00") {
		ignored[path] = true
	}
	return ignored, nil
}
