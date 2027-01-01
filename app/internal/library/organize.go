package library

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sng"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songmeta"
)

// Linux keeps a drive's trash in its root, which may be Songs itself.
var trashDirRe = regexp.MustCompile(`^\.Trash(-[0-9]+)?$`)

type scanned struct {
	abs string
	sng bool
}

// describe reads the tags of a song found by Scan.
func (l *Library) describe(s scanned) model.LibScanSong {
	leaf := filepath.Base(s.abs)
	var title, artist, album, genre, charter, source string
	var year *int
	if s.sng {
		leaf = trimSNG(leaf)
		tags, _ := sng.ReadMetadata(s.abs) // failures are logged there
		title, artist, album, genre = tags["name"], tags["artist"], tags["album"], tags["genre"]
		source = songmeta.GameName(tags["icon"])
		var hasCharter bool
		if charter, hasCharter = tags["charter"]; !hasCharter {
			charter = tags["frets"]
		}
		if m := leadingIntRe.FindStringSubmatch(tags["year"]); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				year = &n
			}
		}
	} else if info, _, ok := songmeta.ReadInfo(s.abs); ok {
		title, artist, album, genre, charter, year, source = info.Title, info.Artist, info.Album, info.Genre, info.Charter, info.Year, info.Source
	}
	song := model.LibScanSong{
		Rel: l.rel(s.abs), IsSNG: s.sng, Year: year, Source: source,
		Album: songid.StripRichTags(album), Genre: songid.StripRichTags(genre),
	}
	song.Title, song.Artist = songid.StripRichTags(title), songid.StripRichTags(artist)
	if song.Title == "" {
		song.Guessed = true
		song.Artist, song.Title = splitName(leaf)
	}
	// Rock Band conversions carry the 2x Bass Pedal mark only in the folder name.
	song.Title = songid.TitleWithTwoX(song.Title, leaf)
	if c := songid.StripRichTags(charter); c != "" {
		song.Charter = &c
	}
	return song
}

// Scan reads every song under a library folder ("" is Songs) with its tags.
func (l *Library) Scan(root string) (model.LibScan, error) {
	scan := model.LibScan{Root: root, Songs: []model.LibScanSong{}, Others: []string{}}
	base, err := l.abs(root)
	if err != nil {
		return scan, err
	}
	if !exists(base) {
		return scan, errors.New("Folder not found. Is the drive connected?")
	}
	var found []scanned
	// walk reports whether there is a song at or below dir.
	var walk func(dir string, depth int) bool
	walk = func(dir string, depth int) bool {
		if depth > filterDepth {
			return false
		}
		entries, err := readDir(dir)
		if err != nil {
			return false
		}
		var files []fs.DirEntry
		hasSongs, hasMarker := false, false
		for _, e := range entries {
			switch {
			case isJunk(e.Name()) || trashDirRe.MatchString(e.Name()):
			case e.IsDir():
				hasSongs = walk(filepath.Join(dir, e.Name()), depth+1) || hasSongs
			default:
				files = append(files, e)
				hasSongs = hasSongs || isSNGName(e.Name())
				hasMarker = hasMarker || isSongMarker(e.Name())
			}
		}
		// A pack with a stray song.ini is still a pack: treating it as one song
		// would move or delete everything in it.
		if dir != base && !hasSongs && hasMarker {
			found = append(found, scanned{abs: dir})
			return true
		}
		if dir != base {
			scan.Others = append(scan.Others, l.rel(dir))
		}
		for _, f := range files {
			if full := filepath.Join(dir, f.Name()); isSNGName(f.Name()) {
				found = append(found, scanned{abs: full, sng: true})
			} else {
				scan.Others = append(scan.Others, l.rel(full))
			}
		}
		return hasSongs
	}
	walk(base, 0)
	scan.Songs = make([]model.LibScanSong, len(found))
	forEach(len(found), workers, func(i int) { scan.Songs[i] = l.describe(found[i]) })
	return scan, nil
}

// pruneEmpty removes the folders and their parents while nothing but system
// junk is left in them.
func (l *Library) pruneEmpty(dirs []string) {
	done := map[string]bool{}
	for _, start := range dirs {
		if done[start] {
			continue
		}
		done[start] = true
		for dir := start; !l.roots.IsRoot(dir) && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			names, err := dirNames(dir)
			if err != nil {
				continue // already gone, its parent may be empty too
			}
			if slices.ContainsFunc(names, func(n string) bool { return !isJunk(n) }) || !removeJunkDir(dir, names) {
				break
			}
		}
	}
}

// removeJunkDir deletes a folder holding only the junk files names.
func removeJunkDir(dir string, names []string) bool {
	for _, name := range names {
		path := filepath.Join(dir, name)
		// A folder with a junk name may hold anything.
		if info, err := os.Lstat(path); err != nil || info.IsDir() {
			return false
		}
		if err := os.Remove(path); err != nil {
			slog.Warn("cannot remove system file", "path", path, "error", err)
			return false
		}
	}
	// Never a link, which os.Remove would take whatever it leads to.
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return false
	}
	if err := os.Remove(dir); err != nil {
		slog.Warn("cannot remove empty folder", "folder", dir, "error", err)
		return false
	}
	return true
}

type relocation struct {
	move model.OrganizeMove
	// at is where the item is now: src, or aside of it.
	src, dest, at string
}

// Relocate moves items exactly as planned. An item that cannot be moved stays
// where it was.
func (l *Library) Relocate(moves []model.OrganizeMove) (model.RelocateResult, error) {
	var result model.RelocateResult
	todo := make([]relocation, len(moves))
	for i, move := range moves {
		src, err := l.abs(move.From)
		if err != nil {
			return result, err
		}
		dest, err := l.abs(move.To)
		if err != nil {
			return result, err
		}
		if l.roots.IsRoot(src) || l.roots.IsRoot(dest) {
			return result, errors.New("Cannot move a library root folder")
		}
		todo[i] = relocation{move: move, src: src, dest: dest, at: src}
	}
	l.stepAside(todo)

	// Those that stepped aside go last.
	ordered := slices.Clone(todo)
	slices.SortStableFunc(ordered, func(a, b relocation) int {
		switch aside := a.at != a.src; {
		case aside == (b.at != b.src):
			return 0
		case aside:
			return 1
		}
		return -1
	})
	for _, t := range ordered {
		if err := l.relocate(t); err != nil {
			slog.Warn("cannot move library item", "from", t.src, "to", t.dest, "error", err)
			result.Failed = append(result.Failed, model.LibBulkFailure{Rel: t.move.From, Error: err.Error()})
			if t.at != t.src {
				l.putBack(t)
			}
			continue
		}
		result.Moved = append(result.Moved, t.move)
	}
	var parents []string
	for _, t := range todo {
		parents = append(parents, filepath.Dir(t.src), filepath.Dir(t.dest))
	}
	l.pruneEmpty(parents)
	l.Invalidate()
	return result, nil
}

// stepAside renames the items that sit where another item, or its own new
// folder, has to go ("Black Sabbath" to "Black Sabbath/Black Sabbath"), and
// those that have to leave the folder they will replace.
func (l *Library) stepAside(todo []relocation) {
	needed := map[string]bool{}
	for _, t := range todo {
		for p := t.dest; !l.roots.IsRoot(p) && p != filepath.Dir(p); p = filepath.Dir(p) {
			needed[roots.FoldPath(p)] = true
		}
	}
	for i := range todo {
		t := &todo[i]
		l.closeAudio(t.src)
		inside := within(roots.FoldPath(t.src), roots.FoldPath(t.dest))
		if !inside && !needed[roots.FoldPath(t.src)] {
			continue
		}
		dir := filepath.Dir(t.src)
		if inside {
			dir = filepath.Dir(t.dest)
		}
		l.names.Lock()
		aside := uniqueDest(dir, filepath.Base(t.src)+".chm-move")
		err := os.Rename(t.src, aside)
		l.names.Unlock()
		if err != nil {
			// The move itself will fail and report it.
			slog.Warn("cannot set library item aside", "path", t.src, "error", err)
			continue
		}
		t.at = aside
	}
}

func (l *Library) relocate(t relocation) error {
	if t.at != t.src {
		l.pruneEmpty([]string{filepath.Dir(t.src)})
	}
	if err := os.MkdirAll(filepath.Dir(t.dest), 0o777); err != nil {
		return err
	}
	return l.moveEntry(t.at, func() (string, error) {
		if taken(t.dest) {
			return "", errItemExists
		}
		return t.dest, nil
	})
}

// putBack returns an item that stepped aside to its folder.
func (l *Library) putBack(t relocation) {
	dir := filepath.Dir(t.src)
	err := os.MkdirAll(dir, 0o777)
	if err == nil {
		l.names.Lock()
		defer l.names.Unlock()
		err = os.Rename(t.at, uniqueDest(dir, filepath.Base(t.src)))
	}
	if err != nil {
		slog.Error("library item left aside", "path", t.at, "from", t.src, "error", err)
	}
}

// RemoveSongs deletes songs as set in Settings, and the folders that leaves
// empty. It returns those that could not be deleted.
func (l *Library) RemoveSongs(rels []string) []model.LibBulkFailure {
	failed := []model.LibBulkFailure{}
	var parents []string
	for _, rel := range rels {
		abs, err := l.abs(rel)
		if err == nil {
			err = l.remove(rel)
		}
		if err != nil {
			slog.Warn("cannot delete song", "rel", rel, "error", err)
			failed = append(failed, model.LibBulkFailure{Rel: rel, Error: err.Error()})
			continue
		}
		parents = append(parents, filepath.Dir(abs))
	}
	l.pruneEmpty(parents)
	l.Invalidate()
	return failed
}
