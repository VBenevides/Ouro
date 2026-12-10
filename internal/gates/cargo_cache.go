package gates

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const cargoTargetDirectory = ".ouro/quality/target"

func isCargoGate(gate Gate) bool {
	return gate.Language == "rust" || len(gate.Command) > 0 && filepath.Base(gate.Command[0]) == "cargo"
}

// prepareCargoTarget adds a persistent project-scoped Cargo target directory.
// An explicit gate value stays under caller control and must be absolute.
func prepareCargoTarget(root string, gate Gate, environment map[string]string) error {
	if !isCargoGate(gate) {
		return nil
	}
	target, explicit := gate.Environment["CARGO_TARGET_DIR"]
	if _, buildTarget := gate.Environment["CARGO_BUILD_TARGET_DIR"]; buildTarget && !explicit {
		return nil
	}
	if explicit {
		if strings.TrimSpace(target) == "" || !filepath.IsAbs(target) {
			return fmt.Errorf("CARGO_TARGET_DIR must be an absolute path, got %q", target)
		}
	} else {
		target = filepath.Join(root, filepath.FromSlash(cargoTargetDirectory))
	}
	if err := os.MkdirAll(target, 0o700); err != nil {
		return fmt.Errorf("prepare Cargo target directory %q: %w", target, err)
	}
	probe, err := os.CreateTemp(target, ".ouro-write-check-")
	if err != nil {
		return fmt.Errorf("prepare Cargo target directory %q: %w", target, err)
	}
	name := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	if closeErr != nil || removeErr != nil {
		return fmt.Errorf("prepare Cargo target directory %q: %w", target, firstError(closeErr, removeErr))
	}
	environment["CARGO_TARGET_DIR"] = target
	return nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
