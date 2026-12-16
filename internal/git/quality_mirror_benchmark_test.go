package git

import (
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkCopyFile measures mirroring one regular input file. copyFile is used
// for every mirrored source file and every copied node_modules entry, so its
// allocation profile scales with the number of files and their sizes.
func BenchmarkCopyFile(b *testing.B) {
	const size = 4 << 20
	root := b.TempDir()
	from := filepath.Join(root, "from.bin")
	if err := os.WriteFile(from, make([]byte, size), 0o600); err != nil {
		b.Fatal(err)
	}
	to := filepath.Join(root, "to.bin")
	info, err := os.Stat(from)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := copyFile(from, to, info.Mode().Perm(), info.ModTime()); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCopyBackUnchanged measures the write-back check for a mirrored input
// that a gate did not modify, the common case at the end of a quality run.
func BenchmarkCopyBackUnchanged(b *testing.B) {
	const size = 4 << 20
	mirrorRoot, source := b.TempDir(), b.TempDir()
	content := make([]byte, size)
	for _, root := range []string{mirrorRoot, source} {
		path := filepath.Join(root, "app.bin")
		if err := os.WriteFile(path, content, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	mirror := &QualityMirror{Root: mirrorRoot, source: source}
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := mirror.copyBack("app.bin"); err != nil {
			b.Fatal(err)
		}
	}
}
