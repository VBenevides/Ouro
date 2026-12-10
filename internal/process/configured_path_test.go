package process

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExpandConfiguredPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(t.TempDir(), "mirror with space")
	absolute := filepath.Join(t.TempDir(), "tool")
	for _, tc := range []struct{ name, input, want string }{
		{"tilde", "~/bin/tool", home + "/bin/tool"},
		{"tilde alone", "~", home},
		{"HOME variable", "$HOME/bin/tool", home + "/bin/tool"},
		{"ROOT variable", "${ROOT}/Cargo.lock", root + "/Cargo.lock"},
		{"ROOT with spaces stays one value", "${ROOT}/my dir/file name", root + "/my dir/file name"},
		{"absolute path unchanged", absolute, absolute},
		{"relative path unchanged", "vendor/Cargo.lock", "vendor/Cargo.lock"},
		{"bare command unchanged", "cargo", "cargo"},
		{"dollar inside value unchanged", "dir/$HOME", "dir/$HOME"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExpandConfiguredPath(tc.input, root)
			if err != nil || got != tc.want {
				t.Fatalf("ExpandConfiguredPath(%q) = %q, %v; want %q", tc.input, got, err, tc.want)
			}
		})
	}
}

func TestExpandConfiguredPathRejectsUnsupportedAndUnsetForms(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	for _, tc := range []struct{ name, input, root, want string }{
		{"unset HOME", "$HOME/bin", "/root", "home directory is not set"},
		{"unset HOME with tilde", "~/bin", "/root", "home directory is not set"},
		{"unset ROOT", "${ROOT}/file", "", "project root is not available"},
		{"other variable", "$TOOLS/bin", "/root", "unsupported form"},
		{"braced HOME", "${HOME}/bin", "/root", "unsupported form"},
		{"HOME prefix of longer name", "$HOMEDIR/bin", "/root", "unsupported form"},
		{"other user", "~other/bin", "/root", "unsupported form"},
		{"command substitution", "$(whoami)/bin", "/root", "unsupported form"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExpandConfiguredPath(tc.input, tc.root)
			if err == nil || got != "" || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExpandConfiguredPath(%q) = %q, %v; want error containing %q", tc.input, got, err, tc.want)
			}
		})
	}
}
