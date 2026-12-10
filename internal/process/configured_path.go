package process

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// ExpandConfiguredPath expands a documented path field without shell evaluation.
// Only a leading "~", "$HOME" or "${ROOT}" is supported. Other values that start
// with "~" or "$" are rejected. All other values are returned unchanged.
func ExpandConfiguredPath(value, root string) (string, error) {
	for _, form := range []struct {
		prefix string
		base   func() (string, error)
	}{
		{"${ROOT}", func() (string, error) { return rootBase(root) }},
		{"$HOME", homeBase},
		{"~", homeBase},
	} {
		if !strings.HasPrefix(value, form.prefix) {
			continue
		}
		rest := value[len(form.prefix):]
		if rest != "" && rest[0] != '/' && rest[0] != '\\' {
			return "", unsupportedPath(value)
		}
		base, err := form.base()
		if err != nil {
			return "", fmt.Errorf("configured path %q: %w", value, err)
		}
		return base + rest, nil
	}
	if strings.HasPrefix(value, "$") || strings.HasPrefix(value, "~") {
		return "", unsupportedPath(value)
	}
	return value, nil
}

func unsupportedPath(value string) error {
	return fmt.Errorf("configured path %q uses an unsupported form; use ~, $HOME or ${ROOT} at the start of the path", value)
}

func homeBase() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("home directory is not set")
	}
	return strings.TrimRight(home, `/\`), nil
}

func rootBase(root string) (string, error) {
	if root == "" {
		return "", errors.New("project root is not available")
	}
	return strings.TrimRight(root, `/\`), nil
}
