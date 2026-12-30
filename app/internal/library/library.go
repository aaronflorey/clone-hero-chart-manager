// Package library manages the song folders: installing downloaded charts,
// browsing, moving, copying and deleting them, and finding songs the user
// already has. Paths from the UI are relative (see package roots), and every
// operation is confined to the library folders.
package library

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/auron-labs/mygo/framework/errorreport"
	"golang.org/x/sync/errgroup"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chartlevels"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/setlist"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// workers bounds the folders and files read at once.
const workers = 16

// Deps are what a Library works with. All fields are required.
type Deps struct {
	Config   *config.Store
	Roots    *roots.Roots
	Setlists *setlist.Store
	Levels   *chartlevels.Cache
	// Trash moves a file or folder to the system trash.
	Trash func(path string) error
	// OpenPath opens a folder in the file manager.
	OpenPath func(path string) error
	// Reveal shows an item in its folder in the file manager.
	Reveal func(path string)
	// CloseAudio releases the open audio files at or below a path. An open file
	// blocks deleting or moving its folder on Windows.
	CloseAudio func(path string)
}

// Library is safe for concurrent use.
type Library struct {
	config     *config.Store
	roots      *roots.Roots
	setlists   *setlist.Store
	levels     *chartlevels.Cache
	trash      func(string) error
	openPath   func(string) error
	reveal     func(string)
	closeAudio func(string)

	// names is held from picking a free name until something exists under it,
	// so that two operations cannot pick the same one and overwrite each other.
	names sync.Mutex

	owned  ownedCache
	thumbs thumbCache
}

// New returns the library described by d.
func New(d Deps) *Library {
	return &Library{
		config: d.Config, roots: d.Roots, setlists: d.Setlists, levels: d.Levels,
		trash: d.Trash, openPath: d.OpenPath, reveal: d.Reveal, closeAudio: d.CloseAudio,
	}
}

// Invalidate forgets what is cached about the library's content. Call it after
// the Songs folder setting changes.
func (l *Library) Invalidate() {
	l.setlists.InvalidateLibraryIndex()
	l.owned.invalidate()
}

// abs resolves a path from the UI.
func (l *Library) abs(rel string) (string, error) {
	r, err := l.roots.Resolve(rel)
	return r.Abs, err
}

// rel is the UI path of a folder found below a library folder.
func (l *Library) rel(abs string) string {
	rel, err := l.roots.Rel(abs)
	if err != nil {
		// Only when the folder's root was removed from the list meanwhile.
		slog.Warn("path is no longer in the library", "path", abs, "error", err)
	}
	return rel
}

// forEach calls fn for every index below n, a bounded number at a time.
func forEach(n, limit int, fn func(i int)) {
	var g errgroup.Group
	g.SetLimit(limit)
	for i := range n {
		g.Go(func() error {
			defer errorreport.RecoverAndRepanicWithTags("library.scan", "library")
			fn(i)
			return nil
		})
	}
	_ = g.Wait() // fn reports nothing
}

// readDir lists a folder, leaving out names that are not valid UTF-8: the UI
// could neither show them nor send them back.
func readDir(dir string) ([]fs.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("cannot read folder", "folder", dir, "error", err)
		}
		return nil, err
	}
	return slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return !utf8.ValidString(e.Name()) }), nil
}

// dirNames are all the names in a folder.
func dirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

var songMarkers = []string{"song.ini", "notes.chart", "notes.mid"}

func isSongMarker(name string) bool {
	return slices.Contains(songMarkers, songid.ToLower(name))
}

// hasMarkerFile reports whether a listing is that of a song folder.
func hasMarkerFile(entries []fs.DirEntry) bool {
	return slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Type().IsRegular() && isSongMarker(e.Name()) })
}

func isSNGName(name string) bool {
	return strings.HasSuffix(songid.ToLower(name), ".sng")
}

// trimSNG removes a ".sng" extension, in any case.
func trimSNG(name string) string {
	if isSNGName(name) {
		return name[:len(name)-len(".sng")]
	}
	return name
}

// splitName splits "Artist - Title"; without a dash all of it is the title.
func splitName(name string) (artist, title string) {
	if i := strings.Index(name, " - "); i > 0 {
		return songid.Trim(name[:i]), songid.Trim(name[i+3:])
	}
	return "", songid.Trim(name)
}

// collator orders names the way the UI does. It is not safe for concurrent use.
func collator() *collate.Collator {
	return collate.New(language.Czech)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// taken reports whether a name is in use. A dangling link counts: writing to it
// would write through it.
func taken(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func within(path, dir string) bool {
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}

// milliseconds since the epoch, with the fraction the file system keeps.
func milliseconds(t time.Time) float64 {
	return float64(t.Unix())*1e3 + float64(t.Nanosecond())/1e6
}
