package osnet

import (
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// sudoInvokerHome returns the invoking user's home when running under sudo so
// snapshots stay visible to `resolvebench rollback --list` without elevation.
func sudoInvokerHome() (string, bool) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return "", false
	}
	sudoUser := os.Getenv("SUDO_USER")
	if sudoUser == "" || sudoUser == "root" {
		return "", false
	}
	u, err := user.Lookup(sudoUser)
	if err != nil || u.HomeDir == "" {
		return "", false
	}
	return u.HomeDir, true
}

// chownToSudoUser hands root-created snapshot paths back to the invoking user.
func chownToSudoUser(path string) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return
	}
	uidStr, gidStr := os.Getenv("SUDO_UID"), os.Getenv("SUDO_GID")
	if uidStr == "" || gidStr == "" {
		return
	}
	uid, err1 := strconv.Atoi(uidStr)
	gid, err2 := strconv.Atoi(gidStr)
	if err1 != nil || err2 != nil {
		return
	}
	_ = os.Chown(path, uid, gid)
}

// SnapshotDir returns the user-scoped directory where network snapshots are stored.
func SnapshotDir() (string, error) {
	if home, ok := sudoInvokerHome(); ok {
		return filepath.Join(home, ".config", "resolvebench", "snapshots"), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "resolvebench", "snapshots"), nil
}

// SaveSnapshot atomically writes a snapshot to disk (temp file + fsync + rename).
func SaveSnapshot(snap *StateSnapshot) (string, error) {
	dir, err := SnapshotDir()
	if err != nil {
		return "", err
	}
	return SaveSnapshotTo(dir, snap)
}

// SaveSnapshotTo saves a snapshot into a specified directory (test-friendly).
func SaveSnapshotTo(dir string, snap *StateSnapshot) (string, error) {
	if snap == nil {
		return "", fmt.Errorf("nil snapshot")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	chownToSudoUser(dir)
	if snap.ID == "" {
		snap.ID = time.Now().UTC().Format("20060102-150405.000")
	}
	if snap.Timestamp.IsZero() {
		snap.Timestamp = time.Now().UTC()
	}

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return "", err
	}

	finalPath := filepath.Join(dir, snap.ID+".json")
	tmpPath := finalPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	chownToSudoUser(finalPath)
	return finalPath, nil
}

// ListSnapshots returns saved snapshots sorted newest first.
func ListSnapshots() ([]StateSnapshot, error) {
	dir, err := SnapshotDir()
	if err != nil {
		return nil, err
	}
	return ListSnapshotsFrom(dir)
}

// ListSnapshotsFrom reads snapshots from a given directory sorted newest first.
func ListSnapshotsFrom(dir string) ([]StateSnapshot, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []StateSnapshot
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var s StateSnapshot
		if err := json.Unmarshal(data, &s); err != nil {
			continue
		}
		if s.ID == "" {
			s.ID = strings.TrimSuffix(e.Name(), ".json")
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Timestamp.After(out[j].Timestamp)
	})
	return out, nil
}

// LoadSnapshot loads a snapshot by ID, or the latest snapshot when id is "" or "latest".
func LoadSnapshot(id string) (*StateSnapshot, error) {
	dir, err := SnapshotDir()
	if err != nil {
		return nil, err
	}
	return LoadSnapshotFrom(dir, id)
}

// LoadSnapshotFrom loads a snapshot by ID from dir.
func LoadSnapshotFrom(dir, id string) (*StateSnapshot, error) {
	if id == "" || id == "latest" {
		list, err := ListSnapshotsFrom(dir)
		if err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("no saved snapshots found")
		}
		s := list[0]
		return &s, nil
	}
	clean := filepath.Base(id)
	if !strings.HasSuffix(clean, ".json") {
		clean += ".json"
	}
	data, err := os.ReadFile(filepath.Join(dir, clean))
	if err != nil {
		return nil, err
	}
	var s StateSnapshot
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return &s, nil
}
