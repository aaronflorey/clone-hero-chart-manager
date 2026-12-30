package chartlevels

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/text/encoding/unicode"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/setlist"
)

type entry struct {
	MtimeMs float64 `json:"mtimeMs"`
	Size    int64   `json:"size"`
	Levels  string  `json:"levels"`
	Insts   string  `json:"insts"`
}

// Cache remembers the content of charts until their notes file changes. It is
// safe for concurrent use.
type Cache struct {
	entries *setlist.JSONCache[entry]
}

// NewCache keeps the cache in dataDir.
func NewCache(dataDir string) *Cache {
	// The version in the name drops old results when the reading of notes
	// changes.
	return &Cache{setlist.NewJSONCache[entry](filepath.Join(dataDir, "levels-index-v4.json"), 2*time.Second)}
}

// Content returns the content of a song folder. It reports false without a
// readable notes file.
func (c *Cache) Content(folder string) (Content, bool) {
	f, ok := setlist.NotesStat(folder)
	if !ok {
		return Content{}, false
	}
	if hit, ok := c.entries.Get(f.Path); ok && hit.MtimeMs == f.MtimeMs && hit.Size == f.Size {
		return Content{hit.Levels, hit.Insts}, true
	}
	data, err := os.ReadFile(f.Path)
	if err != nil {
		slog.Warn("cannot read chart", "path", f.Path, "error", err)
		return Content{}, false
	}
	var found Content
	if strings.HasSuffix(strings.ToLower(f.Path), ".chart") {
		// The decoder replaces invalid bytes and never fails.
		text, _ := unicode.UTF8.NewDecoder().Bytes(data)
		found = Chart(text)
	} else {
		found = MIDI(data)
	}
	c.entries.Put(f.Path, entry{f.MtimeMs, f.Size, found.Levels, found.Insts})
	return found, true
}

// Flush saves pending cache changes.
func (c *Cache) Flush() {
	c.entries.Flush()
}
