// Package setlist manages Clone Hero setlists (Documents/Clone Hero/Setlists)
// and resolves their song hashes against the library. The game reads setlists
// at startup, so a new one appears after a restart.
package setlist

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songmeta"
)

const extension = ".setlist"

var forbiddenRe = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

// knownName is the last seen artist and title of a setlist song. A setlist only
// has hashes, so without it a deleted song could not be told from any other.
type knownName struct {
	Artist string `json:"artist"`
	Title  string `json:"title"`
}

// Store is safe for concurrent use.
type Store struct {
	dir      string
	songsDir func() string

	// files serializes the read-modify-write of setlist files.
	files sync.Mutex

	hashes *JSONCache[hashEntry]
	names  *JSONCache[knownName]

	// scanMu lets only one library scan run; mu guards the finished index.
	scanMu    sync.Mutex
	mu        sync.Mutex
	index     map[string]librarySong
	indexedAt time.Time
}

// New returns the setlists of the game in documentsDir, keeping caches in
// dataDir. songsDir returns the current Songs folder.
func New(documentsDir, dataDir string, songsDir func() string) *Store {
	return &Store{
		dir:      filepath.Join(documentsDir, "Clone Hero", "Setlists"),
		songsDir: songsDir,
		hashes:   NewJSONCache[hashEntry](filepath.Join(dataDir, "hash-index.json"), 2*time.Second),
		names:    NewJSONCache[knownName](filepath.Join(dataDir, "setlist-names.json"), 1500*time.Millisecond),
	}
}

// Dir is where Clone Hero keeps setlists.
func (s *Store) Dir() string {
	return s.dir
}

// Flush saves pending cache changes.
func (s *Store) Flush() {
	s.hashes.Flush()
	s.names.Flush()
}

// path is the file of a setlist name, which cannot leave the setlist folder.
func (s *Store) path(name string) (string, error) {
	clean := songid.Trim(forbiddenRe.ReplaceAllString(name, ""))
	if clean == "" {
		return "", errors.New("Invalid setlist name")
	}
	// At most 100 UTF-16 units; a cut surrogate pair becomes U+FFFD.
	if units := utf16.Encode([]rune(clean)); len(units) > 100 {
		clean = string(utf16.Decode(units[:100]))
	}
	return filepath.Join(s.dir, clean+extension), nil
}

func (s *Store) read(name string) ([]Entry, error) {
	path, err := s.path(name)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read setlist: %w", err)
	}
	return Decode(data), nil
}

// List returns the setlists sorted by name.
func (s *Store) List() []model.PlaylistInfo {
	out := []model.PlaylistInfo{}
	files, err := os.ReadDir(s.dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("cannot list setlists", "folder", s.dir, "error", err)
		}
		return out
	}
	for _, f := range files {
		if !strings.HasSuffix(songid.ToLower(f.Name()), extension) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.dir, f.Name()))
		if err != nil {
			slog.Warn("skipping unreadable setlist", "file", f.Name(), "error", err)
			continue
		}
		out = append(out, model.PlaylistInfo{Name: strings.TrimSuffix(f.Name(), extension), Count: len(Decode(data))})
	}
	order := collate.New(language.Czech)
	slices.SortStableFunc(out, func(a, b model.PlaylistInfo) int { return order.CompareString(a.Name, b.Name) })
	return out
}

// Add appends song folders to a setlist, creating it if needed. Songs already
// in it are skipped and keep their speed.
func (s *Store) Add(name string, folders []string) (model.PlaylistAddResult, error) {
	var result model.PlaylistAddResult
	path, err := s.path(name)
	if err != nil {
		return result, err
	}
	s.files.Lock()
	defer s.files.Unlock()
	if err := os.MkdirAll(s.dir, 0o777); err != nil {
		return result, fmt.Errorf("create setlist folder: %w", err)
	}
	var entries []Entry
	if data, err := os.ReadFile(path); err == nil {
		entries = Decode(data)
	} else if !errors.Is(err, fs.ErrNotExist) {
		// Writing now would replace a setlist that could not be read.
		return result, fmt.Errorf("read setlist: %w", err)
	}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		seen[e.Hash] = true
	}
	for _, folder := range folders {
		hash, ok := SongHash(folder)
		switch {
		case !ok:
			result.MissingHash++
		case seen[hash]:
			result.Skipped++
		default:
			seen[hash] = true
			entries = append(entries, Entry{Hash: hash, Speed: 100})
			result.Added++
		}
	}
	if err := writeAtomic(path, Encode(entries)); err != nil {
		return model.PlaylistAddResult{}, fmt.Errorf("write setlist: %w", err)
	}
	result.Total = len(entries)
	return result, nil
}

// Delete removes a setlist. Deleting a missing one is not an error.
func (s *Store) Delete(name string) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	s.files.Lock()
	defer s.files.Unlock()
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete setlist: %w", err)
	}
	return nil
}

// Rename renames a setlist, never over another one.
func (s *Store) Rename(oldName, newName string) error {
	src, err := s.path(oldName)
	if err != nil {
		return err
	}
	dst, err := s.path(newName)
	if err != nil {
		return err
	}
	s.files.Lock()
	defer s.files.Unlock()
	if _, err := os.Stat(src); err != nil {
		return errors.New("Setlist not found")
	}
	if _, err := os.Stat(dst); err == nil {
		return errors.New("A setlist with that name already exists")
	}
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("rename setlist: %w", err)
	}
	return nil
}

// Remove takes songs out of a setlist by hash.
func (s *Store) Remove(name string, hashes []string) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	s.files.Lock()
	defer s.files.Unlock()
	entries, err := s.read(name)
	if err != nil {
		return err
	}
	entries = slices.DeleteFunc(entries, func(e Entry) bool { return slices.Contains(hashes, e.Hash) })
	if err := writeAtomic(path, Encode(entries)); err != nil {
		return fmt.Errorf("write setlist: %w", err)
	}
	return nil
}

// resolve reads a setlist for display: an unreadable one has no songs, but a
// bad name is an error.
func (s *Store) resolve(name string) ([]Entry, map[string]librarySong, error) {
	if _, err := s.path(name); err != nil {
		return nil, nil, err
	}
	entries, err := s.read(name)
	if err != nil {
		slog.Warn("cannot show setlist", "name", name, "error", err)
		return nil, nil, nil
	}
	return entries, s.libraryIndex(), nil
}

// Songs lists a setlist against the library. A song no longer there has its
// last known name, if it was ever seen.
func (s *Store) Songs(name string) ([]model.PlaylistSong, error) {
	entries, index, err := s.resolve(name)
	if err != nil {
		return nil, err
	}
	root := s.songsDir()
	out := make([]model.PlaylistSong, 0, len(entries))
	for _, e := range entries {
		song, found := index[e.Hash]
		known, remembered := s.names.Get(e.Hash)
		if !found {
			out = append(out, model.PlaylistSong{Hash: e.Hash, Artist: known.Artist, Title: known.Title})
			continue
		}
		if now := (knownName{song.artist, song.title}); song.title != "" && (!remembered || known != now) {
			s.names.Put(e.Hash, now)
		}
		out = append(out, model.PlaylistSong{
			Hash: e.Hash, Artist: song.artist, Title: song.title, Found: true,
			Rel: filepath.ToSlash(relative(root, song.dir)),
		})
	}
	return out, nil
}

// Tracks is the player queue of a setlist: the songs found in the library, in
// setlist order.
func (s *Store) Tracks(name string) ([]model.PlayerTrack, error) {
	entries, index, err := s.resolve(name)
	if err != nil {
		return nil, err
	}
	root := s.songsDir()
	out := []model.PlayerTrack{}
	for _, e := range entries {
		if song, ok := index[e.Hash]; ok {
			info, _, _ := songmeta.ReadInfo(song.dir)
			out = append(out, model.PlayerTrack{
				Rel: relative(root, song.dir), Title: song.title, Artist: song.artist,
				LengthSeconds: info.LengthSeconds,
			})
		}
	}
	return out, nil
}

// relative is dir below root, "" for root itself.
func relative(root, dir string) string {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		slog.Warn("song is outside the Songs folder", "songs", root, "song", dir, "error", err)
		return dir
	}
	if rel == "." {
		return ""
	}
	return rel
}
