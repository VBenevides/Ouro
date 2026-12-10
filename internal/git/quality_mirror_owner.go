package git

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	qualityMirrorPrefix  = "ouro-inputs-"
	qualityOwnerSuffix   = ".owner"
	qualityOwnerVersion  = 1
	maxQualityOwnerBytes = 4096
)

type qualityMirrorOwner struct {
	Version int    `json:"version"`
	PID     int    `json:"pid"`
	Start   string `json:"start,omitempty"`
	Project string `json:"project"`
	Mirror  string `json:"mirror"`
}

// QualityMirrorRecovery describes one recovery pass over a scratch directory.
type QualityMirrorRecovery struct {
	Removed    []string
	BytesFreed int64
	Failures   []error
}

var removeQualityMirror = os.RemoveAll

func qualityOwnerPath(root string) string { return root + qualityOwnerSuffix }

func qualityProjectIdentity(source string) string {
	if resolved, err := filepath.EvalSymlinks(source); err == nil {
		return resolved
	}
	return source
}

func writeQualityOwner(root, source string) error {
	pid := os.Getpid()
	owner := qualityMirrorOwner{Version: qualityOwnerVersion, PID: pid, Start: processStartIdentity(pid), Project: qualityProjectIdentity(source), Mirror: filepath.Base(root)}
	data, err := json.Marshal(owner)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(qualityOwnerPath(root), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	return errors.Join(writeErr, file.Close())
}

func readQualityOwner(path string) (qualityMirrorOwner, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return qualityMirrorOwner{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxQualityOwnerBytes {
		return qualityMirrorOwner{}, errors.New("owner record is not a bounded regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return qualityMirrorOwner{}, err
	}
	var owner qualityMirrorOwner
	if err := json.Unmarshal(data, &owner); err != nil {
		return qualityMirrorOwner{}, err
	}
	if owner.Version != qualityOwnerVersion || owner.PID <= 0 || owner.Project == "" || owner.Mirror == "" {
		return qualityMirrorOwner{}, errors.New("owner record is invalid")
	}
	return owner, nil
}

// qualityOwnerEnded returns true only when the recorded process is proven gone.
// A live process without a verifiable start identity is treated as the owner.
func qualityOwnerEnded(owner qualityMirrorOwner) bool {
	if !processAlive(owner.PID) {
		return true
	}
	current := processStartIdentity(owner.PID)
	return owner.Start != "" && current != "" && owner.Start != current
}

// RecoverQualityMirrors removes abandoned mirrors owned by source. Entries
// without a matching, valid owner record are left untouched.
func RecoverQualityMirrors(source, scratchDir string) (QualityMirrorRecovery, error) {
	var report QualityMirrorRecovery
	source, err := filepath.Abs(source)
	if err != nil {
		return report, err
	}
	if scratchDir == "" {
		scratchDir = os.TempDir()
	} else if !filepath.IsAbs(scratchDir) {
		scratchDir = filepath.Join(source, scratchDir)
	}
	entries, err := os.ReadDir(scratchDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return report, nil
		}
		return report, fmt.Errorf("scan quality scratch directory %q: %w", scratchDir, err)
	}
	project := qualityProjectIdentity(source)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), qualityMirrorPrefix) && strings.HasSuffix(entry.Name(), qualityOwnerSuffix) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		ownerPath := filepath.Join(scratchDir, name)
		owner, err := readQualityOwner(ownerPath)
		root := strings.TrimSuffix(name, qualityOwnerSuffix)
		if err != nil || owner.Project != project || owner.Mirror != root || !qualityOwnerEnded(owner) {
			continue
		}
		freed, removeErr := removeAbandonedQualityMirror(filepath.Join(scratchDir, root), ownerPath)
		report.BytesFreed += freed
		if removeErr != nil {
			report.Failures = append(report.Failures, fmt.Errorf("remove abandoned quality mirror %q: %w", filepath.Join(scratchDir, root), removeErr))
			continue
		}
		report.Removed = append(report.Removed, filepath.Join(scratchDir, root))
	}
	return report, nil
}

func removeAbandonedQualityMirror(root, ownerPath string) (int64, error) {
	info, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, os.Remove(ownerPath)
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, errors.New("mirror path is not a directory")
	}
	before := qualityDirectorySize(root)
	removeErr := removeQualityMirror(root)
	freed := before - qualityDirectorySize(root)
	if removeErr != nil {
		return freed, removeErr
	}
	return freed, os.Remove(ownerPath)
}

func qualityDirectorySize(root string) int64 {
	var size int64
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, infoErr := entry.Info(); infoErr == nil && info.Mode().IsRegular() {
			size += info.Size()
		}
		return nil
	})
	return size
}
