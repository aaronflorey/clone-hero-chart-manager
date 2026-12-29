package setlist

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"sync"
	"time"
)

// JSONCache is a map persisted as a JSON object. It is read on first use and
// written some time after a change, so that a library scan does not rewrite it
// for every song. It only saves recomputing, so a lost or damaged file is not
// an error. It is safe for concurrent use.
type JSONCache[V any] struct {
	path  string
	delay time.Duration

	mu      sync.Mutex
	entries map[string]V
	timer   *time.Timer
	dirty   bool

	writeMu sync.Mutex
}

// NewJSONCache returns the cache stored at path, saved delay after a change.
func NewJSONCache[V any](path string, delay time.Duration) *JSONCache[V] {
	return &JSONCache[V]{path: path, delay: delay}
}

func (c *JSONCache[V]) loadLocked() {
	if c.entries != nil {
		return
	}
	data, err := os.ReadFile(c.path)
	if err == nil {
		err = json.Unmarshal(data, &c.entries, jsontext.AllowInvalidUTF8(true))
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("cannot load cache, starting empty", "path", c.path, "error", err)
		c.entries = nil
	}
	if c.entries == nil {
		c.entries = map[string]V{}
	}
}

// Get returns an entry.
func (c *JSONCache[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	v, ok := c.entries[key]
	return v, ok
}

// Put stores an entry and schedules a save.
func (c *JSONCache[V]) Put(key string, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	c.entries[key] = value
	c.dirty = true
	if c.timer == nil {
		c.timer = time.AfterFunc(c.delay, c.Flush)
	}
}

// Snapshot returns a copy of all entries.
func (c *JSONCache[V]) Snapshot() map[string]V {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	return maps.Clone(c.entries)
}

// Replace sets all entries, taking ownership of the map, and saves them now.
func (c *JSONCache[V]) Replace(entries map[string]V) {
	c.mu.Lock()
	c.entries = entries
	c.dirty = true
	c.mu.Unlock()
	c.Flush()
}

// Flush saves pending changes now.
func (c *JSONCache[V]) Flush() {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	c.mu.Lock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	if !c.dirty {
		c.mu.Unlock()
		return
	}
	c.dirty = false
	data, err := json.Marshal(c.entries, json.Deterministic(true), jsontext.AllowInvalidUTF8(true))
	c.mu.Unlock()

	if err == nil {
		err = writeAtomic(c.path, data)
	}
	if err != nil {
		slog.Warn("cannot save cache", "path", c.path, "error", err)
	}
}

// writeAtomic goes through a temporary file, so a crash cannot leave a
// truncated one.
func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o666); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
