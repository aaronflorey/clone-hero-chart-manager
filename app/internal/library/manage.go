package library

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/foldertmpl"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sng"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

var errItemExists = errors.New("An item with that name already exists")

func itemName(name string) (string, error) {
	clean := foldertmpl.PortableName(songid.Trim(forbiddenRe.ReplaceAllString(name, "")))
	if clean == "" || clean == "." || clean == ".." {
		return "", errors.New("Invalid name")
	}
	return clean, nil
}

// CreateFolder makes a new folder in rel.
func (l *Library) CreateFolder(rel, name string) error {
	parent, err := l.abs(rel)
	if err != nil {
		return err
	}
	clean, err := itemName(name)
	if err != nil {
		return err
	}
	dir := filepath.Join(parent, clean)
	if exists(dir) {
		return errors.New("A folder with that name already exists")
	}
	return os.Mkdir(dir, 0o777)
}

// Rename renames a library item within its folder.
func (l *Library) Rename(relItem, newName string) error {
	src, err := l.abs(relItem)
	if err != nil {
		return err
	}
	if l.roots.IsRoot(src) {
		return errors.New("Cannot rename a library root folder")
	}
	l.closeAudio(src)
	clean, err := itemName(newName)
	if err != nil {
		return err
	}
	// The whole target is resolved again, so that the parent part of relItem
	// cannot lead outside either.
	parts := strings.FieldsFunc(relItem, func(r rune) bool { return r == '/' || r == '\\' })
	dest, err := l.abs(path.Join(path.Join(parts[:max(len(parts)-1, 0)]...), clean))
	if err != nil {
		return err
	}
	l.names.Lock()
	defer l.names.Unlock()
	if taken(dest) {
		return errItemExists
	}
	if err := os.Rename(src, dest); err != nil {
		return err
	}
	l.Invalidate()
	return nil
}

// Trash deletes a library item as set in Settings.
func (l *Library) Trash(relItem string) error {
	if err := l.remove(relItem); err != nil {
		return err
	}
	l.Invalidate()
	return nil
}

func (l *Library) remove(relItem string) error {
	abs, err := l.abs(relItem)
	if err != nil {
		return err
	}
	if l.roots.IsRoot(abs) {
		return errors.New("Cannot delete a library root folder")
	}
	return l.removePath(abs)
}

// ReplaceBroken deletes a broken song after its replacement was installed at
// installAbs and returns where the replacement is. A replacement that only got
// " (2)" because of the broken folder takes over its name. A folder the user
// has repaired meanwhile is left alone.
func (l *Library) ReplaceBroken(brokenRel, installAbs string) (string, error) {
	broken, err := l.abs(brokenRel)
	if err != nil {
		return "", err
	}
	songs := l.roots.SongsRoot()
	if broken == songs {
		return "", errors.New("Cannot replace the Songs root")
	}
	installed, err := filepath.Abs(installAbs)
	if err != nil {
		return "", fmt.Errorf("resolve the installed folder: %w", err)
	}
	fromSongs, err := filepath.Rel(songs, installed)
	if err != nil {
		return "", errors.New("Path is outside the library")
	}
	inst, err := l.abs(fromSongs)
	if err != nil {
		return "", err
	}
	if names, err := dirNames(broken); err == nil {
		// A replacement installed inside the broken folder would go with it.
		if _, problem := inspect(names); problem != "" && !within(roots.FoldPath(inst), roots.FoldPath(broken)) {
			if err := l.removePath(broken); err != nil {
				return "", err
			}
			if err := l.takeName(&inst, broken); err != nil {
				return "", err
			}
		}
	}
	l.Invalidate()
	rel, err := filepath.Rel(songs, inst)
	if err != nil {
		return "", fmt.Errorf("locate the installed folder: %w", err)
	}
	if rel == "." {
		return "", nil
	}
	return filepath.ToSlash(rel), nil
}

// takeName renames the numbered copy *inst to the freed name of broken.
func (l *Library) takeName(inst *string, broken string) error {
	l.names.Lock()
	defer l.names.Unlock()
	numberedName := strings.HasPrefix(songid.ToLower(filepath.Base(*inst)), songid.ToLower(filepath.Base(broken))+" (")
	if filepath.Dir(*inst) != filepath.Dir(broken) || taken(broken) || !numberedName {
		return nil
	}
	if err := os.Rename(*inst, broken); err != nil {
		return err
	}
	*inst = broken
	return nil
}

// UnpackSNG turns a .sng file into a song folder next to it, deletes the file
// and returns the folder.
func (l *Library) UnpackSNG(ctx context.Context, relItem string) (string, error) {
	src, err := l.abs(relItem)
	if err != nil {
		return "", err
	}
	notSNG := errors.New("Not a .sng file")
	if !isSNGName(src) {
		return "", notSNG
	}
	info, err := os.Stat(src)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || !sng.IsSNG(src) {
		return "", notSNG
	}
	parent := filepath.Dir(src)
	name, err := l.reserveUnpacked(parent, sng.FolderName(trimSNG(filepath.Base(src))))
	if err != nil {
		return "", err
	}
	out, err := sng.Extract(ctx, src, parent, name)
	if err != nil {
		return "", err
	}
	if err := l.removePath(src); err != nil {
		return "", err
	}
	l.Invalidate()
	return l.roots.Rel(out)
}

// reserveUnpacked creates a new folder for the content of a .sng file and
// returns its name. Extract must not be given the name of an existing folder.
func (l *Library) reserveUnpacked(dir, name string) (string, error) {
	l.names.Lock()
	defer l.names.Unlock()
	dest := uniqueDest(dir, name)
	if err := os.Mkdir(dest, 0o777); err != nil {
		return "", fmt.Errorf("create song folder: %w", err)
	}
	return filepath.Base(dest), nil
}

// Move moves a library item into another folder, numbering it on a name clash.
func (l *Library) Move(srcRelItem, destRelDir string) error {
	src, err := l.abs(srcRelItem)
	if err != nil {
		return err
	}
	if l.roots.IsRoot(src) {
		return errors.New("Cannot move a library root folder")
	}
	l.closeAudio(src)
	destDir, err := l.abs(destRelDir)
	if err != nil {
		return err
	}
	err = l.moveEntry(src, func() (string, error) {
		dest := uniqueDest(destDir, filepath.Base(src))
		if within(dest, src) {
			return "", errors.New("Cannot move a folder into itself")
		}
		return dest, nil
	})
	if err != nil {
		return err
	}
	l.Invalidate()
	return nil
}

// MoveOut moves items to a folder outside Songs, a quarantine for duplicates
// that works where there is no trash, as under Wine.
func (l *Library) MoveOut(relItems []string, destAbsDir string) error {
	destDir, err := filepath.Abs(destAbsDir)
	if err != nil {
		return fmt.Errorf("resolve the destination: %w", err)
	}
	info, err := os.Stat(destDir)
	if err != nil {
		return errors.New("Destination folder does not exist")
	}
	if !info.IsDir() {
		return errors.New("Destination is not a folder")
	}
	base := l.roots.SongsRoot()
	// Ignoring case on every system: NTFS does, so "g:\songs\q" is inside
	// "G:\Songs".
	if lower, baseLower := songid.ToLower(destDir), songid.ToLower(base); lower == baseLower || within(lower, baseLower) {
		return errors.New("Pick a folder outside the Songs library, otherwise Clone Hero will scan the duplicates again")
	}
	for _, rel := range relItems {
		if err := l.moveOne(rel, base, destDir); err != nil {
			return err
		}
	}
	l.Invalidate()
	return nil
}

func (l *Library) moveOne(rel, songs, destDir string) error {
	src, err := l.abs(rel)
	if err != nil {
		return err
	}
	if src == songs {
		return errors.New("Cannot move the Songs root")
	}
	l.closeAudio(src)
	dest, toCopy, err := l.renameTo(src, func() (string, error) { return uniqueDest(destDir, filepath.Base(src)), nil })
	if !toCopy {
		return err
	}
	// The original is deleted, not trashed: this has to work without a shell.
	if err := copyClaimed(src, dest); err != nil {
		return err
	}
	if err := os.RemoveAll(src); err != nil {
		slog.Warn("cannot remove moved original", "path", src, "copy", dest, "error", err)
		return fmt.Errorf(`Copied "%s" to the destination, but could not remove the original (is it open in the game?). Remove it manually.`, filepath.Base(src))
	}
	return nil
}

// Copy copies a library item into a folder, numbering it on a name clash.
func (l *Library) Copy(srcRelItem, destRelDir string) error {
	src, err := l.abs(srcRelItem)
	if err != nil {
		return err
	}
	destDir, err := l.abs(destRelDir)
	if err != nil {
		return err
	}
	dest, err := l.claimCopy(src, destDir)
	if err != nil {
		return err
	}
	if err := copyClaimed(src, dest); err != nil {
		return err
	}
	l.Invalidate()
	return nil
}

// claimCopy claims a free name for a copy of src in destDir.
func (l *Library) claimCopy(src, destDir string) (string, error) {
	l.names.Lock()
	defer l.names.Unlock()
	dest := uniqueDest(destDir, filepath.Base(src))
	if within(dest, src) {
		return "", errCopyIntoItself
	}
	return dest, claim(src, dest)
}

// Open shows a library folder in the file manager.
func (l *Library) Open(rel string) error {
	abs, err := l.abs(rel)
	if err != nil {
		return err
	}
	if err := l.openPath(abs); err != nil {
		return fmt.Errorf("open %s: %w", abs, err)
	}
	return nil
}

// Reveal shows a library item in its folder.
func (l *Library) Reveal(relItem string) error {
	abs, err := l.abs(relItem)
	if err != nil {
		return err
	}
	l.reveal(abs)
	return nil
}
