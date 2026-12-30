package library

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
)

// ExtraFolders lists the chart folders outside Songs.
func (l *Library) ExtraFolders() []model.ExtraFolderInfo {
	return l.roots.ExtraFolders()
}

// AddExtraFolder adds a chart folder. It may not be Songs, lie inside it or
// contain it, which would show the same charts twice.
func (l *Library) AddExtraFolder(absPath string) (model.ExtraFolderInfo, error) {
	var none model.ExtraFolderInfo
	abs, err := filepath.Abs(absPath)
	if err != nil || !isDir(abs) {
		return none, errors.New("Folder not found")
	}
	songs, folded := roots.FoldPath(l.roots.SongsRoot()), roots.FoldPath(abs)
	sep := string(filepath.Separator)
	switch {
	case folded == songs:
		return none, errors.New("This is already your Songs folder")
	case within(folded, songs):
		return none, errors.New("This folder is inside your Songs folder, open it under Songs instead")
	case strings.HasPrefix(songs, strings.TrimSuffix(folded, sep)+sep):
		return none, errors.New("This folder contains your Songs folder, pick a different one")
	}
	id := roots.FolderID(abs)
	listed := false
	if _, err := l.config.Update(func(c *model.AppConfig) {
		listed = slices.ContainsFunc(c.ExtraFolders, func(p string) bool { return roots.FolderID(p) == id })
		if !listed {
			c.ExtraFolders = append(c.ExtraFolders, abs)
		}
	}); err != nil {
		return none, err
	}
	if listed {
		return none, errors.New("This folder is already in the list")
	}
	folders := l.roots.ExtraFolders()
	i := slices.IndexFunc(folders, func(f model.ExtraFolderInfo) bool { return f.ID == id })
	if i < 0 {
		return none, errors.New("This folder is no longer in your list")
	}
	return folders[i], nil
}

// RemoveExtraFolder stops showing a chart folder. Its files stay.
func (l *Library) RemoveExtraFolder(id string) error {
	_, err := l.config.Update(func(c *model.AppConfig) {
		c.ExtraFolders = slices.DeleteFunc(c.ExtraFolders, func(p string) bool { return roots.FolderID(p) == id })
	})
	return err
}
