// Package roots maps between the relative paths the UI uses and the library
// folders: Songs, whose paths have no prefix, and any extra chart folders, whose
// paths start with "::<id>", e.g. "::a1b2c3d4/Rock/Artist - Song". Every
// library operation converts paths here, so none can escape its folder.
package roots

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// ExtPrefix starts the relative paths of extra folders.
const ExtPrefix = "::"

var errOutside = errors.New("Path is outside the library")

// FoldPath is the form of a path to compare: Windows and macOS ignore case,
// Linux does not.
func FoldPath(path string) string {
	if platform.IsLinux {
		return path
	}
	return songid.ToLower(path)
}

// FolderID is the stable identifier of an extra folder, derived from its path.
func FolderID(path string) string {
	sum := sha1.Sum([]byte(FoldPath(absolute(path))))
	return hex.EncodeToString(sum[:])[:8]
}

// Roots are the configured library folders.
type Roots struct {
	config *config.Store
}

// New returns the library folders configured in store.
func New(store *config.Store) *Roots {
	return &Roots{config: store}
}

// ExtraFolders lists the chart folders outside Songs.
func (r *Roots) ExtraFolders() []model.ExtraFolderInfo {
	return extraFolders(r.config.Get())
}

func extraFolders(c model.AppConfig) []model.ExtraFolderInfo {
	folders := make([]model.ExtraFolderInfo, len(c.ExtraFolders))
	for i, p := range c.ExtraFolders {
		path := absolute(p)
		name := filepath.Base(path)
		if name == string(filepath.Separator) || name == "." {
			name = p
		}
		folders[i] = model.ExtraFolderInfo{ID: FolderID(p), Path: path, Name: name}
	}
	return folders
}

// SongsRoot is the absolute Songs folder.
func (r *Roots) SongsRoot() string {
	return absolute(r.config.Get().SongsDir)
}

// Resolved is where a relative path leads.
type Resolved struct {
	// Base is the library folder and Abs the path in it.
	Base, Abs string
	// Extra is nil for Songs.
	Extra *model.ExtraFolderInfo
}

// Resolve turns a path from the UI into an absolute one. It fails if the path
// leads outside its folder or names a folder that is no longer listed.
func (r *Roots) Resolve(rel string) (Resolved, error) {
	c := r.config.Get()
	res := Resolved{Base: absolute(c.SongsDir)}
	rest := rel
	if after, ok := strings.CutPrefix(rel, ExtPrefix); ok {
		id := after
		rest = ""
		if i := strings.IndexAny(after, `\/`); i >= 0 {
			id, rest = after[:i], after[i+1:]
		}
		folders := extraFolders(c)
		i := slices.IndexFunc(folders, func(f model.ExtraFolderInfo) bool { return f.ID == id })
		if i < 0 {
			return Resolved{}, errors.New("This folder is no longer in your list")
		}
		res.Extra, res.Base = &folders[i], folders[i].Path
	}
	res.Abs = join(res.Base, rest)
	if !inside(res.Abs, res.Base) {
		return Resolved{}, errOutside
	}
	return res, nil
}

// Rel turns an absolute path into the relative one for the UI.
func (r *Roots) Rel(abs string) (string, error) {
	a := absolute(abs)
	c := r.config.Get()
	if songs := absolute(c.SongsDir); inside(a, songs) {
		return relative(songs, a)
	}
	for _, f := range extraFolders(c) {
		if inside(a, f.Path) {
			rel, err := relative(f.Path, a)
			if err != nil || rel == "" {
				return ExtPrefix + f.ID, err
			}
			return ExtPrefix + f.ID + "/" + rel, nil
		}
	}
	return "", errOutside
}

// IsRoot reports whether a path is a library folder itself, which must never be
// deleted or moved.
func (r *Roots) IsRoot(abs string) bool {
	a := absolute(abs)
	c := r.config.Get()
	return a == absolute(c.SongsDir) || slices.ContainsFunc(extraFolders(c), func(f model.ExtraFolderInfo) bool { return f.Path == a })
}

// Contains reports whether a path lies in a library folder.
func (r *Roots) Contains(abs string) bool {
	a := absolute(abs)
	c := r.config.Get()
	return inside(a, absolute(c.SongsDir)) ||
		slices.ContainsFunc(extraFolders(c), func(f model.ExtraFolderInfo) bool { return inside(a, f.Path) })
}

// absolute cleans a path and resolves it against the working directory.
func absolute(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path) // only without a working directory
	}
	return abs
}

// join resolves rest against base. Unlike filepath.Join, a rooted rest replaces
// base, so that it is rejected rather than silently nested.
func join(base, rest string) string {
	switch {
	case filepath.IsAbs(rest):
		return filepath.Clean(rest)
	case rest != "" && os.IsPathSeparator(rest[0]):
		return filepath.Join(filepath.VolumeName(base)+string(filepath.Separator), rest)
	}
	return filepath.Join(base, rest)
}

func inside(abs, base string) bool {
	if abs == base {
		return true
	}
	if !strings.HasSuffix(base, string(filepath.Separator)) {
		base += string(filepath.Separator)
	}
	return strings.HasPrefix(abs, base)
}

// relative is the slash separated path of abs below base, "" for base itself.
func relative(base, abs string) (string, error) {
	rel, err := filepath.Rel(base, abs)
	if err != nil {
		return "", err
	}
	if rel == "." {
		return "", nil
	}
	return filepath.ToSlash(rel), nil
}
