package setlist

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songmeta"
)

const (
	indexTTL = 5 * time.Minute
	maxDepth = 6
)

var (
	songMarkers = []string{"song.ini", "notes.chart", "notes.mid"}
	// notesFiles are the chart files of a song, the preferred one first.
	notesFiles = []string{"notes.chart", "notes.mid"}
)

// SongHash is the uppercase hex MD5 of a song's notes file, which is how Clone
// Hero identifies songs in setlists. It reports false without a readable one.
func SongHash(folder string) (string, bool) {
	for _, name := range notesFiles {
		sum, err := md5File(filepath.Join(folder, name))
		if err == nil {
			return sum, true
		}
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("cannot hash chart", "folder", folder, "file", name, "error", err)
		}
	}
	return "", false
}

func md5File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return strings.ToUpper(hex.EncodeToString(h.Sum(nil))), nil
}

// NotesFile is the notes file of a song. A cached result about it stays valid
// while its modification time and size do.
type NotesFile struct {
	Path    string
	MtimeMs float64
	Size    int64
}

// NotesStat finds the notes file of a song folder, notes.chart first.
func NotesStat(folder string) (NotesFile, bool) {
	for _, name := range notesFiles {
		path := filepath.Join(folder, name)
		if info, err := os.Stat(path); err == nil {
			// The exact arithmetic of the cache files already on disk.
			t := info.ModTime()
			mtime := float64(t.Unix())*1e3 + float64(t.Nanosecond())/1e6
			return NotesFile{Path: path, MtimeMs: mtime, Size: info.Size()}, true
		}
	}
	return NotesFile{}, false
}

type hashEntry struct {
	MtimeMs float64 `json:"mtimeMs"`
	Size    int64   `json:"size"`
	Hash    string  `json:"hash"`
}

func (e hashEntry) matches(f NotesFile) bool {
	return e.MtimeMs == f.MtimeMs && e.Size == f.Size
}

// SongHashCached is SongHash, computed only when the notes file changed since
// last time. Hashing a whole library reads hundreds of megabytes.
func (s *Store) SongHashCached(folder string) (string, bool) {
	f, ok := NotesStat(folder)
	if !ok {
		return "", false
	}
	if hit, ok := s.hashes.Get(f.Path); ok && hit.matches(f) {
		return hit.Hash, true
	}
	hash, ok := SongHash(folder)
	if ok {
		s.hashes.Put(f.Path, hashEntry{f.MtimeMs, f.Size, hash})
	}
	return hash, ok
}

// librarySong is what a setlist hash resolves to.
type librarySong struct {
	artist, title, dir string
}

// InvalidateLibraryIndex forgets the in-memory library index. Call it after any
// change to the library, or setlists miss new and moved songs for a while.
func (s *Store) InvalidateLibraryIndex() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.index = nil
}

func (s *Store) cachedIndex() map[string]librarySong {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.indexedAt) >= indexTTL {
		return nil
	}
	return s.index
}

// libraryIndex maps the hash of every song in Songs to the song.
func (s *Store) libraryIndex() map[string]librarySong {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	if index := s.cachedIndex(); index != nil {
		return index
	}

	old := s.hashes.Snapshot()
	// Only songs seen now, so deleted ones drop out of the cache.
	next := map[string]hashEntry{}
	index := map[string]librarySong{}
	changed := false

	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > maxDepth {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			slog.Warn("cannot scan library folder", "folder", dir, "error", err)
			return
		}
		isSong := slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
			return e.Type().IsRegular() && slices.Contains(songMarkers, songid.ToLower(e.Name()))
		})
		if !isSong {
			for _, e := range entries {
				if e.IsDir() {
					walk(filepath.Join(dir, e.Name()), depth+1)
				}
			}
			return
		}
		f, ok := NotesStat(dir)
		if !ok {
			return
		}
		var hash string
		if cached, ok := old[f.Path]; ok && cached.matches(f) {
			hash = cached.Hash
		} else {
			hash, _ = SongHash(dir)
			changed = true
		}
		if hash == "" {
			return
		}
		next[f.Path] = hashEntry{f.MtimeMs, f.Size, hash}
		index[hash] = readLibrarySong(dir)
	}
	walk(s.songsDir(), 0)

	if changed || len(next) != len(old) {
		s.hashes.Replace(next)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.index, s.indexedAt = index, time.Now()
	return index
}

// readLibrarySong takes artist and title from song.ini, else from an
// "Artist - Title" folder name. Color tags stay; the UI renders them.
func readLibrarySong(dir string) librarySong {
	meta := songmeta.ReadMeta(dir)
	artist, title := "", filepath.Base(dir)
	if i := strings.Index(title, " - "); i > 0 {
		artist, title = title[:i], title[i+3:]
	}
	if meta.Artist != nil && *meta.Artist != "" {
		artist = *meta.Artist
	}
	if meta.Name != nil && *meta.Name != "" {
		title = *meta.Name
	}
	return librarySong{artist: songid.Trim(artist), title: songid.Trim(title), dir: dir}
}
