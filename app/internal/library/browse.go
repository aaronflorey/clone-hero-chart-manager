package library

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/djherbis/times"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songmeta"
)

const (
	countDepth  = 10
	filterDepth = 12
)

var audioRe = regexp.MustCompile(`\.(ogg|opus|mp3|wav|flac|m4a|mogg)$`)

// Junk the system leaves in folders, besides AppleDouble "._*" files.
var junkNames = []string{".ds_store", "thumbs.db", "desktop.ini"}

func isJunk(name string) bool {
	lower := songid.ToLower(name)
	return slices.Contains(junkNames, lower) || strings.HasPrefix(lower, "._")
}

// inspect tells from a folder's file names whether it is a song and whether it
// looks like a broken one: it has a part of a song but lacks another, typically
// after a conversion that only copied the audio.
func inspect(names []string) (isSong bool, problem model.LibProblem) {
	var hasChart, hasAudio, hasIni bool
	for _, name := range names {
		lower := songid.ToLower(name)
		isSong = isSong || slices.Contains(songMarkers, lower)
		hasChart = hasChart || lower == "notes.chart" || lower == "notes.mid"
		hasIni = hasIni || lower == "song.ini"
		hasAudio = hasAudio || audioRe.MatchString(lower)
	}
	switch {
	case !hasChart && hasAudio:
		problem = model.ProblemChart
	case hasChart && !hasAudio:
		problem = model.ProblemAudio
	case !hasChart && !hasAudio && hasIni:
		problem = model.ProblemBoth
	}
	return isSong, problem
}

// entry describes the item at path.
func entry(name, path string, info fs.FileInfo) model.LibEntry {
	e := model.LibEntry{Name: name, Type: model.EntryFile, Size: info.Size(), MtimeMs: milliseconds(info.ModTime())}
	if info.IsDir() {
		e.Type = model.EntryDir
	}
	if t, err := times.Stat(path); err != nil {
		slog.Warn("cannot read creation time", "path", path, "error", err)
	} else if t.HasBirthTime() {
		e.BirthtimeMs = milliseconds(t.BirthTime())
	}
	return e
}

// ListFolders returns the folders directly in Songs, for choosing a target.
func (l *Library) ListFolders() []string {
	songsDir := l.config.Get().SongsDir
	out := []string{}
	entries, err := readDir(songsDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if isDir(filepath.Join(songsDir, e.Name())) {
			out = append(out, e.Name())
		}
	}
	slices.SortStableFunc(out, collator().CompareString)
	return out
}

// List returns the content of a library folder, folders first.
func (l *Library) List(rel string) (model.LibListing, error) {
	listing := model.LibListing{Path: rel, Entries: []model.LibEntry{}}
	abs, err := l.abs(rel)
	if err != nil {
		return listing, err
	}
	// Songs is created on first use; listing must not create anything else.
	if !exists(abs) {
		switch {
		case abs == l.roots.SongsRoot():
			if err := os.MkdirAll(abs, 0o777); err != nil {
				return listing, fmt.Errorf("create the Songs folder: %w", err)
			}
		case l.roots.IsRoot(abs):
			return listing, errors.New("Folder not found. Is the drive connected?")
		default:
			listing.Missing = true
			return listing, nil
		}
	}
	all, err := readDir(abs)
	if err != nil {
		return listing, nil // shown as empty, readDir logged why
	}
	all = slices.DeleteFunc(all, func(e fs.DirEntry) bool { return isJunk(e.Name()) })
	got := make([]*model.LibEntry, len(all))
	forEach(len(all), workers, func(i int) {
		full := filepath.Join(abs, all[i].Name())
		info, err := os.Stat(full)
		if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
			return
		}
		e := entry(all[i].Name(), full, info)
		if info.IsDir() {
			names, err := dirNames(full)
			if err != nil {
				slog.Warn("cannot read folder", "folder", full, "error", err)
			}
			e.IsSong, e.Problem = inspect(names)
		}
		got[i] = &e
	})
	for _, e := range got {
		if e != nil {
			listing.Entries = append(listing.Entries, *e)
		}
	}
	order := collator()
	slices.SortStableFunc(listing.Entries, func(a, b model.LibEntry) int {
		if a.Type != b.Type {
			if a.Type == model.EntryDir {
				return -1
			}
			return 1
		}
		return order.CompareString(a.Name, b.Name)
	})
	return listing, nil
}

// countSongs counts the song folders and loose .sng files at or below abs.
func countSongs(abs string, depth int) int {
	if depth > countDepth {
		return 0
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return 0
	}
	if hasMarkerFile(entries) {
		return 1
	}
	total := 0
	for _, e := range entries {
		if e.IsDir() {
			total += countSongs(filepath.Join(abs, e.Name()), depth+1)
		} else if e.Type().IsRegular() && isSNGName(e.Name()) {
			total++
		}
	}
	return total
}

// FolderCounts returns the number of songs in each folder of rel.
func (l *Library) FolderCounts(rel string) (map[string]int, error) {
	out := map[string]int{}
	abs, err := l.abs(rel)
	if err != nil {
		return nil, err
	}
	entries, err := readDir(abs)
	if err != nil {
		return out, nil // no badges, readDir logged why
	}
	dirs := slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return !e.IsDir() })
	counts := make([]int, len(dirs))
	forEach(len(dirs), workers, func(i int) { counts[i] = countSongs(filepath.Join(abs, dirs[i].Name()), 0) })
	for i, d := range dirs {
		out[d.Name()] = counts[i]
	}
	return out, nil
}

// SongsUnder is the player queue of a folder: all song folders in it, ordered
// by artist and title. Loose .sng files cannot be played.
func (l *Library) SongsUnder(rel string) ([]model.PlayerTrack, error) {
	root, err := l.abs(rel)
	if err != nil {
		return nil, err
	}
	var folders []string
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > countDepth {
			return
		}
		entries, err := readDir(dir)
		if err != nil {
			return
		}
		if hasMarkerFile(entries) {
			folders = append(folders, dir)
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				walk(filepath.Join(dir, e.Name()), depth+1)
			}
		}
	}
	walk(root, 0)

	tracks := make([]model.PlayerTrack, len(folders))
	forEach(len(folders), workers, func(i int) {
		t := model.PlayerTrack{Rel: l.rel(folders[i]), Title: filepath.Base(folders[i])}
		if info, _, ok := songmeta.ReadInfo(folders[i]); ok {
			t.Title = cmp.Or(info.Title, t.Title)
			t.Artist = info.Artist
			t.LengthSeconds = info.LengthSeconds
		}
		tracks[i] = t
	})
	order := collator()
	slices.SortStableFunc(tracks, func(a, b model.PlayerTrack) int {
		return cmp.Or(order.CompareString(a.Artist, b.Artist), order.CompareString(a.Title, b.Title))
	})
	return tracks, nil
}

type subfolder struct {
	path    string
	isSong  bool
	problem model.LibProblem
	// entry is set for the folders to report.
	entry *model.LibEntry
}

// filterSongs walks the folders below rel and returns those match accepts,
// named by their path below rel. It descends into everything but healthy songs.
func (l *Library) filterSongs(rel string, match func(isSong bool, problem model.LibProblem) bool) ([]model.LibEntry, error) {
	base, err := l.abs(rel)
	if err != nil {
		return nil, err
	}
	out := []model.LibEntry{}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > filterDepth {
			return
		}
		entries, err := readDir(dir)
		if err != nil {
			return
		}
		dirs := slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return !e.IsDir() || isJunk(e.Name()) })
		subs := make([]*subfolder, len(dirs))
		forEach(len(dirs), workers, func(i int) {
			full := filepath.Join(dir, dirs[i].Name())
			names, err := dirNames(full)
			if err != nil {
				slog.Warn("cannot read folder", "folder", full, "error", err)
				return
			}
			s := &subfolder{path: full}
			s.isSong, s.problem = inspect(names)
			subs[i] = s
			if !match(s.isSong, s.problem) {
				return
			}
			info, err := os.Stat(full)
			if err != nil {
				return // deleted meanwhile
			}
			name, err := filepath.Rel(base, full)
			if err != nil || !utf8.ValidString(name) {
				return
			}
			e := entry(filepath.ToSlash(name), full, info)
			e.IsSong, e.Problem = s.isSong, s.problem
			s.entry = &e
		})
		for _, s := range subs {
			if s == nil {
				continue
			}
			if s.entry != nil {
				out = append(out, *s.entry)
			}
			if !s.isSong || s.problem != "" {
				walk(s.path, depth+1)
			}
		}
	}
	walk(base, 0)
	order := collator()
	slices.SortStableFunc(out, func(a, b model.LibEntry) int { return order.CompareString(a.Name, b.Name) })
	return out, nil
}

// FindBroken returns the broken songs in rel and all its folders.
func (l *Library) FindBroken(rel string) ([]model.LibEntry, error) {
	return l.filterSongs(rel, func(_ bool, problem model.LibProblem) bool { return problem != "" })
}

// FindSongs returns the healthy songs in rel and all its folders.
func (l *Library) FindSongs(rel string) ([]model.LibEntry, error) {
	return l.filterSongs(rel, func(isSong bool, problem model.LibProblem) bool { return isSong && problem == "" })
}
