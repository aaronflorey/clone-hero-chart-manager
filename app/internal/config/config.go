// Package config persists the user settings in config.json.
package config

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/natefinch/atomic"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/foldertmpl"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

// document is config.json. Keys this version does not know are kept.
type document struct {
	model.AppConfig
	Unknown map[string]jsontext.Value `json:",embed"`
}

// Store is the settings. It is safe for concurrent use.
type Store struct {
	path  string
	roots []string

	mu  sync.Mutex
	doc *document // nil until loaded
}

// New returns the settings kept in dataDir. searchRoots are where shipped tools
// and the game are looked for, see SearchRoots. Nothing is read yet.
func New(dataDir string, searchRoots []string) *Store {
	return &Store{path: filepath.Join(dataDir, "config.json"), roots: slices.Clone(searchRoots)}
}

// Load reads the settings and detects the game and tools. Detection walks the
// disk, so call it off the UI thread; otherwise the first use does it.
func (s *Store) Load() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
}

// Get returns a copy of the settings.
func (s *Store) Get() model.AppConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.load().AppConfig)
}

// Set applies a JSON object holding any subset of the settings and saves them.
// Only the keys present change, to null or false too; "hotkeys" is merged key
// by key. The returned settings are current even if saving failed.
func (s *Store) Set(patch jsontext.Value) (model.AppConfig, error) {
	var keys map[string]jsontext.Value
	if err := json.Unmarshal(patch, &keys, lenient); err != nil {
		return s.Get(), fmt.Errorf("read settings change: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := overlay(*s.load(), keys)
	if err != nil {
		return clone(s.doc.AppConfig), fmt.Errorf("apply settings change: %w", err)
	}
	return s.save(next)
}

// Update changes the settings through change and saves them. change must not
// call the Store.
func (s *Store) Update(change func(*model.AppConfig)) (model.AppConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := *s.load()
	next.AppConfig = clone(next.AppConfig)
	change(&next.AppConfig)
	next.AppConfig = clone(next.AppConfig) // change may have kept references
	return s.save(next)
}

// Reset restores the defaults, except the library and game paths and the window
// geometry: without them the user would lose the library.
func (s *Store) Reset() (model.AppConfig, error) {
	def := s.defaults()
	return s.Update(func(c *model.AppConfig) {
		def.SongsDir = c.SongsDir
		def.ExtraFolders = c.ExtraFolders
		def.CHExePath = c.CHExePath
		def.YARGExePath = c.YARGExePath
		def.WindowState = c.WindowState
		*c = def
	})
}

func (s *Store) save(next document) (model.AppConfig, error) {
	s.doc = &next
	data, err := json.Marshal(next, lenient, json.Deterministic(true), jsontext.WithIndent("  "))
	if err == nil {
		err = os.MkdirAll(filepath.Dir(s.path), 0o755)
	}
	if err == nil {
		err = atomic.WriteFile(s.path, bytes.NewReader(data))
	}
	if err != nil {
		err = fmt.Errorf("save settings to %s: %w", s.path, err)
	}
	return clone(next.AppConfig), err
}

// load must be called with mu held.
func (s *Store) load() *document {
	if s.doc != nil {
		return s.doc
	}
	def := s.defaults()
	s.doc = &document{AppConfig: def}

	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s.doc
	}
	var stored map[string]jsontext.Value
	if err == nil {
		err = json.Unmarshal(data, &stored, lenient)
	}
	if err != nil {
		slog.Error("using default settings", "path", s.path, "error", err)
		return s.doc
	}
	// One key at a time, so that a bad value only loses that setting.
	for key, value := range stored {
		next, err := overlay(*s.doc, map[string]jsontext.Value{key: value})
		if err != nil {
			slog.Warn("ignoring invalid setting", "path", s.path, "key", key, "error", err)
			continue
		}
		s.doc = &next
	}
	// Shipped tools win over stored paths, which may be stale.
	if def.C3BinDir != "" {
		s.doc.C3BinDir = def.C3BinDir
	}
	if def.OnyxPath != "" {
		s.doc.OnyxPath = def.OnyxPath
	}
	return s.doc
}

// Stored files may hold what other JSON writers let through.
var lenient = json.JoinOptions(jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true))

// overlay returns base with the top-level keys of patch replaced.
func overlay(base document, patch map[string]jsontext.Value) (document, error) {
	data, err := json.Marshal(base, lenient)
	if err != nil {
		return document{}, err
	}
	var merged map[string]jsontext.Value
	if err := json.Unmarshal(data, &merged, lenient); err != nil {
		return document{}, err
	}
	for key, value := range patch {
		if key == "hotkeys" {
			if value, err = mergeObjects(merged[key], value); err != nil {
				return document{}, fmt.Errorf("hotkeys: %w", err)
			}
		}
		merged[key] = value
	}
	if data, err = json.Marshal(merged, lenient); err != nil {
		return document{}, err
	}
	// Decoding into an empty value replaces nested objects instead of merging
	// into the old ones.
	var next document
	err = json.Unmarshal(data, &next, lenient)
	return next, err
}

// mergeObjects overrides the members of base with those of patch. A null patch
// changes nothing.
func mergeObjects(base, patch jsontext.Value) (jsontext.Value, error) {
	var merged, over map[string]jsontext.Value
	if err := json.Unmarshal(base, &merged, lenient); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(patch, &over, lenient); err != nil {
		return nil, err
	}
	maps.Copy(merged, over)
	return json.Marshal(merged, lenient)
}

// clone copies c so that nothing in it is shared.
func clone(c model.AppConfig) model.AppConfig {
	c.DupPreferInstruments = slices.Clone(c.DupPreferInstruments)
	c.ExtraFolders = slices.Clone(c.ExtraFolders)
	if c.LibraryLast != nil {
		last := *c.LibraryLast
		if last.Tool != nil {
			last.Tool = new(*last.Tool)
		}
		c.LibraryLast = &last
	}
	if c.WindowState != nil {
		c.WindowState = new(*c.WindowState)
	}
	return c
}

func (s *Store) defaults() model.AppConfig {
	// Retina makes 100 % look noticeably larger on macOS.
	uiScale, toggle := 1.0, "Control+I"
	if platform.IsMac {
		uiScale, toggle = 0.9, "Command+I"
	}
	return model.AppConfig{
		SongsDir:               detectSongsDir(s.roots),
		C3BinDir:               detect7zDir(s.roots),
		OnyxPath:               detectOnyx(s.roots),
		Database:               model.DatabaseRhythmVerse,
		System:                 model.SystemCH,
		NormalizeLoudness:      true,
		RecordsPerPage:         25,
		UIScale:                uiScale,
		Hotkeys:                model.HotkeyConfig{ToggleOverlay: toggle},
		ShowTips:               true,
		PreviewVolume:          0.5,
		ReminderPosition:       model.ReminderBottomRight,
		DupPreferInstruments:   []string{},
		ExtraFolders:           []string{},
		FolderTemplate:         foldertmpl.Default,
		AutoCheckUpdates:       true,
		LibraryView:            model.LibraryCards,
		LibrarySort:            model.LibrarySort{Key: "name", Dir: model.Ascending},
		EncoreFormat:           model.EncoreFolder,
		DownloadVideos:         true,
		RBFormat:               model.RBConvert,
		MaxConcurrentDownloads: 2,
		AutoClearFinished:      true,
		DeleteMode:             model.DeleteTrash,
	}
}
