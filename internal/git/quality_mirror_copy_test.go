package git

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCopyFilePreservesLargeFileContentModeAndTime(t *testing.T) {
	root := t.TempDir()
	from := filepath.Join(root, "from.bin")
	content := bytes.Repeat([]byte("0123456789abcdef"), 6000) // 96 KiB, several compare chunks
	if err := os.WriteFile(from, content, 0o600); err != nil {
		t.Fatal(err)
	}
	modified := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(from, modified, modified); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(from)
	if err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(root, "to.bin")
	if err := copyFile(from, to, info.Mode().Perm(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	copied, err := os.ReadFile(to)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(copied, content) {
		t.Fatalf("copied %d bytes, want %d identical bytes", len(copied), len(content))
	}
	target, err := os.Stat(to)
	if err != nil {
		t.Fatal(err)
	}
	if target.Mode().Perm() != info.Mode().Perm() {
		t.Fatalf("copied mode = %v, want %v", target.Mode().Perm(), info.Mode().Perm())
	}
	if !target.ModTime().Equal(info.ModTime()) {
		t.Fatalf("copied modification time = %v, want %v", target.ModTime(), info.ModTime())
	}
}

func TestCopyBackComparesWholeFilesAndRestoresEdits(t *testing.T) {
	mirrorRoot, source := t.TempDir(), t.TempDir()
	content := bytes.Repeat([]byte("mirrored-input\n"), 6000) // 90 KiB
	mirrorPath := filepath.Join(mirrorRoot, "input.bin")
	sourcePath := filepath.Join(source, "input.bin")
	for _, path := range []string{mirrorPath, sourcePath} {
		if err := os.WriteFile(path, content, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	mirror := &QualityMirror{Root: mirrorRoot, source: source}
	unchanged := time.Unix(1_700_000_100, 0)
	if err := os.Chtimes(sourcePath, unchanged, unchanged); err != nil {
		t.Fatal(err)
	}
	if err := mirror.copyBack("input.bin"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(unchanged) {
		t.Fatal("an unchanged input was rewritten")
	}

	edited := append([]byte(nil), content...)
	edited[len(edited)-1] = 'X'
	if err := os.WriteFile(sourcePath, edited, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := mirror.copyBack("input.bin"); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restored, content) {
		t.Fatal("a changed input was not restored from the mirror")
	}
}
