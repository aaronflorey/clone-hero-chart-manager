package library

import (
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"golang.org/x/text/encoding/unicode"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// ownedTTL keeps repeated lookups from rescanning a large library.
const ownedTTL = time.Minute

// ownedIndex maps the key of every song in Songs to where it is.
type ownedIndex struct {
	keys  []string
	paths map[string][]string
}

type ownedCache struct {
	// scan lets only one scan run; mu guards the rest.
	scan  sync.Mutex
	mu    sync.Mutex
	index *ownedIndex
	at    time.Time
	// generation counts invalidations, so that a scan overtaken by a change is
	// not kept.
	generation int
}

func (c *ownedCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.index = nil
	c.generation++
}

func (l *Library) ownedSongs() *ownedIndex {
	c := &l.owned
	c.scan.Lock()
	defer c.scan.Unlock()
	c.mu.Lock()
	index, generation := c.index, c.generation
	fresh := time.Since(c.at) < ownedTTL
	c.mu.Unlock()
	if index != nil && fresh {
		return index
	}
	index = scanOwned(l.roots.SongsRoot())
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation == c.generation {
		c.index, c.at = index, time.Now()
	}
	return index
}

type ownedSong struct {
	path, name string
	sng        bool
}

func scanOwned(songsDir string) *ownedIndex {
	var found []ownedSong
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > installDepth {
			return
		}
		entries, err := readDir(dir)
		if err != nil {
			return
		}
		if hasMarkerFile(entries) {
			found = append(found, ownedSong{path: dir, name: filepath.Base(dir)})
			return
		}
		for _, e := range entries {
			full := filepath.Join(dir, e.Name())
			if e.IsDir() {
				walk(full, depth+1)
			} else if e.Type()&fs.ModeType == 0 && isSNGName(e.Name()) {
				found = append(found, ownedSong{path: full, name: e.Name(), sng: true})
			}
		}
	}
	walk(songsDir, 0)

	keys := make([]string, len(found))
	forEach(len(found), workers, func(i int) { keys[i] = found[i].key() })

	index := &ownedIndex{keys: []string{}, paths: map[string][]string{}}
	for i, song := range found {
		if keys[i] == "" {
			continue
		}
		rel, err := filepath.Rel(songsDir, song.path)
		if err != nil || rel == "." {
			rel = filepath.Base(song.path)
		}
		if _, ok := index.paths[keys[i]]; !ok {
			index.keys = append(index.keys, keys[i])
		}
		index.paths[keys[i]] = append(index.paths[keys[i]], rel)
	}
	return index
}

var (
	iniNameRe   = iniLine("name")
	iniArtistRe = iniLine("artist")
)

func iniLine(key string) *regexp.Regexp {
	space := "[" + songid.SpaceClass + "]*"
	return regexp.MustCompile(`(?m)^` + space + songid.FoldASCII(key) + space + `=` + space + `([^\n\r\x{2028}\x{2029}]+)`)
}

// iniSong reads artist and title from song.ini. It reports false when the file
// is unreadable or has neither.
func iniSong(folder string) (artist, title string, ok bool) {
	data, err := os.ReadFile(filepath.Join(folder, "song.ini"))
	if err != nil {
		return "", "", false
	}
	text, err := unicode.UTF8.NewDecoder().String(string(data))
	if err != nil {
		slog.Warn("cannot decode song.ini", "folder", folder, "error", err)
		return "", "", false
	}
	value := func(re *regexp.Regexp) string {
		if m := re.FindStringSubmatch(text); m != nil {
			return songid.Trim(m[1])
		}
		return ""
	}
	artist, title = value(iniArtistRe), value(iniNameRe)
	return artist, title, artist != "" || title != ""
}

// key is empty for a song without a title.
func (s ownedSong) key() string {
	var artist, title string
	if s.sng {
		artist, title = splitName(trimSNG(s.name))
	} else {
		var ok bool
		if artist, title, ok = iniSong(s.path); !ok {
			artist, title = splitName(s.name)
		}
		if title != "" {
			title = songid.TitleWithTwoX(title, s.name)
		}
	}
	if title == "" {
		return ""
	}
	return songid.SongKey(artist, title)
}

// OwnedKeys are the keys (see songid.SongKey) of the songs in Songs, a hint for
// marking search results the user probably has.
func (l *Library) OwnedKeys() []string {
	return slices.Clone(l.ownedSongs().keys)
}

// OwnedFolders are the paths, relative to Songs, of the items matching a song.
// More than one means duplicates.
func (l *Library) OwnedFolders(artist, title string) []string {
	return append([]string{}, l.ownedSongs().paths[songid.SongKey(artist, title)]...)
}
