package backup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ErrNotOwner refuses a directory that the current user doesn't own. Root is
// refused on another user's directory too: it would leave files behind that
// the service user can't open.
var ErrNotOwner = errors.New("the directory belongs to another user")

// checkOwner returns ErrNotOwner unless the current user owns info's file.
func checkOwner(info fs.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w: its owner can't be read", ErrNotOwner)
	}
	if uid := os.Geteuid(); uid < 0 || uint32(uid) != stat.Uid {
		return ErrNotOwner
	}
	return nil
}

// insideDir reports whether path is dir or lies under it, after making both
// absolute and resolving symbolic links. A path that doesn't exist yet
// resolves through its longest existing parent. A hard link isn't detected.
func insideDir(dir, path string) (bool, error) {
	resolvedDir, err := resolve(dir)
	if err != nil {
		return false, fmt.Errorf("resolve the data directory: %w", err)
	}
	resolvedPath, err := resolve(path)
	if err != nil {
		return false, fmt.Errorf("resolve the path: %w", err)
	}
	relative, err := filepath.Rel(resolvedDir, resolvedPath)
	if err != nil {
		return false, err
	}
	outside := relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator))
	return !outside, nil
}

// resolve makes path absolute and resolves its symbolic links. The parts
// that don't exist yet are joined back on unchanged.
func resolve(path string) (string, error) {
	current, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			return filepath.Join(append([]string{resolved}, missing...)...), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append([]string{filepath.Base(current)}, missing...)
		current = parent
	}
}

// syncDir makes dir's entries durable.
func syncDir(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = handle.Sync()
	return errors.Join(err, handle.Close())
}

// syncEach fsyncs every file and directory under dir, children before their
// directory.
func syncEach(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			if err := syncEach(path); err != nil {
				return err
			}
			continue
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		err = file.Sync()
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
	return syncDir(dir)
}
