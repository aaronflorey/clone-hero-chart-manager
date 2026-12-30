package library

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	copydir "github.com/otiai10/copy"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

const (
	removeRetries = 10
	removeDelay   = 100 * time.Millisecond
	trashTries    = 5
	trashDelay    = 150 * time.Millisecond
)

var errCopyIntoItself = errors.New("Cannot copy a folder into itself")

// removePath deletes a library item, to the trash or for good as set in
// Settings. All deletions in the library go through it.
func (l *Library) removePath(abs string) error {
	l.closeAudio(abs)
	if l.config.Get().DeleteMode == model.DeletePermanent {
		// Windows releases files that were just closed with a small delay.
		for i := 1; ; i++ {
			err := os.RemoveAll(abs)
			if err == nil || i > removeRetries || !transient(err) {
				return err
			}
			time.Sleep(time.Duration(i) * removeDelay)
		}
	}
	for i := 1; ; i++ {
		err := l.trash(abs)
		if err == nil {
			return nil
		}
		if i >= trashTries {
			return err
		}
		time.Sleep(trashDelay)
	}
}

// ext is the extension of a name as the UI sees it: a leading dot starts a
// hidden name, not an extension.
func ext(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 && name != ".." {
		return name[i:]
	}
	return ""
}

// numbered is the first of "stem.ext", "stem (2).ext", ... that is free in dir.
func numbered(dir, stem, ext string) string {
	path := filepath.Join(dir, stem+ext)
	for i := 2; taken(path); i++ {
		path = filepath.Join(dir, stem+" ("+strconv.Itoa(i)+")"+ext)
	}
	return path
}

// uniqueDest is a free path for name in dir.
func uniqueDest(dir, name string) string {
	e := ext(name)
	if path := filepath.Join(dir, name); !taken(path) {
		return path
	}
	return numbered(dir, strings.TrimSuffix(name, e), e)
}

// claim creates an empty stand-in for src at dest, which holds the name until
// src is copied over it. The caller holds l.names.
func claim(src, dest string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o777); err != nil {
		return err
	}
	if info.IsDir() {
		return os.Mkdir(dest, 0o777)
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	return f.Close()
}

// copyClaimed copies src over the dest that claim made, or removes dest again.
func copyClaimed(src, dest string) error {
	if err := copyTree(src, dest, ""); err != nil {
		removeFailed(dest)
		return err
	}
	return nil
}

// renameTo renames src to the destination that pick chooses while no other
// operation can take it. On another drive it claims the destination instead and
// reports that src is still to be copied there.
func (l *Library) renameTo(src string, pick func() (string, error)) (dest string, toCopy bool, err error) {
	l.names.Lock()
	defer l.names.Unlock()
	if dest, err = pick(); err != nil {
		return "", false, err
	}
	err = os.Rename(src, dest)
	if err == nil || !crossDevice(err) {
		return dest, false, err
	}
	if err := claim(src, dest); err != nil {
		return dest, false, err
	}
	return dest, true, nil
}

// moveEntry renames src, or copies it and removes the original when the
// destination is on another drive. Other failures, such as a song open in the
// game, leave everything as it was.
func (l *Library) moveEntry(src string, pick func() (string, error)) error {
	dest, toCopy, err := l.renameTo(src, pick)
	if !toCopy {
		return err
	}
	if err := copyClaimed(src, dest); err != nil {
		return err
	}
	return l.removePath(src)
}

// isLink reports a symlink, or a Windows junction, which shows as irregular.
func isLink(path string, mode fs.FileMode) bool {
	if mode&fs.ModeIrregular != 0 {
		_, err := os.Readlink(path)
		return err == nil
	}
	return mode&fs.ModeSymlink != 0
}

// copyTree copies a file or folder to dest. Relative symlinks that stay within
// src are copied as they are, so that they lead into the copy; others get
// their targets made absolute, so that they still lead to the same place. A
// link to a file below contentRoot, unless that is "", is copied as that file,
// for a source that does not outlive the copy.
func copyTree(src, dest, contentRoot string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	if isLink(src, info.Mode()) {
		if isDir(dest) {
			return fmt.Errorf("copy %s: cannot overwrite folder %s with a link", src, dest)
		}
		return copyLink(src, src, dest)
	}
	if contentRoot != "" {
		var err error
		if contentRoot, err = filepath.EvalSymlinks(contentRoot); err != nil {
			return fmt.Errorf("copy %s: %w", src, err)
		}
	}
	// A folder reached by another spelling of its path would be copied into
	// itself until the disk is full. Links on the way to dest are such a spelling.
	if info.IsDir() {
		dir := filepath.Dir(dest)
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
		}
		for ; ; dir = filepath.Dir(dir) {
			if parent, err := os.Stat(dir); err == nil && os.SameFile(info, parent) {
				return errCopyIntoItself
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	reserved := isDir(dest)
	err = copydir.Copy(src, dest, copydir.Options{
		Skip: func(info os.FileInfo, from, to string) (bool, error) {
			if !isLink(from, info.Mode()) {
				return false, nil
			}
			if file, err := filepath.EvalSymlinks(from); err == nil && contentRoot != "" && within(file, contentRoot) && !isDir(file) {
				return true, copyFile(file, to)
			}
			return true, copyLink(src, from, to)
		},
		PermissionControl: func(info fs.FileInfo, path string) (func(*error), error) {
			// A folder made by the caller keeps its mode: a read-only source
			// would otherwise leave a folder the user cannot delete.
			if reserved && path == dest {
				return func(*error) {}, nil
			}
			return copydir.PerservePermission(info, path)
		},
		// Runs after each entry. Windows users expect a copied file to keep its
		// modification time; elsewhere it gets the time of the copy.
		OnError: func(from, to string, err error) error {
			if err != nil || !platform.IsWindows {
				return err
			}
			info, err := os.Lstat(from)
			if err != nil || !info.Mode().IsRegular() {
				return err
			}
			return os.Chtimes(to, time.Time{}, info.ModTime())
		},
	})
	if err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	return nil
}

// copyLink recreates at dest the link at path, which is part of a copy of tree.
func copyLink(tree, path, dest string) error {
	target, err := os.Readlink(path)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(target) {
		full := filepath.Join(filepath.Dir(path), target)
		if rel, err := filepath.Rel(tree, full); err != nil || !filepath.IsLocal(rel) {
			target = full
		}
	}
	if err := os.Remove(dest); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Symlink(target, dest)
}

// copyFile copies the content and mode of src, following links, over dest.
func copyFile(src, dest string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Chmod(info.Mode().Perm())
}

// removeFailed discards a partly written copy.
func removeFailed(path string) {
	if err := os.RemoveAll(path); err != nil {
		slog.Warn("cannot remove incomplete copy", "path", path, "error", err)
	}
}
