package config_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func stored(t *testing.T, dir string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestExistingFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	write(t, filepath.Join(dir, "config.json"), `{
  "songsDir": "/charts", "c3BinDir": "/old/7z", "onyxPath": "/my/onyx", "uiScale": 1.2,
  "hideOwned": true, "recordsPerPage": "many", "retired": {"a": [1]},
  "libraryLast": {"cwd": "::ab12/Rock", "tool": null, "filtersOpen": true},
  "windowState": {"x": -8, "y": 0, "width": 1200, "height": 800, "maximized": true}
}`)
	s := config.New(dir, nil)

	c := s.Get()
	if c.SongsDir != "/charts" || c.C3BinDir != "/old/7z" || c.OnyxPath != "/my/onyx" || c.UIScale != 1.2 || !c.HideOwned {
		t.Errorf("stored values lost: %+v", c)
	}
	// A bad value and missing keys take the defaults.
	if c.RecordsPerPage != 25 || !c.AutoClearFinished || c.Hotkeys.ToggleOverlay == "" {
		t.Errorf("defaults missing: %+v", c)
	}
	if c.LibraryLast == nil || c.LibraryLast.Cwd != "::ab12/Rock" || c.WindowState == nil || c.WindowState.X != -8 {
		t.Errorf("nested values lost: %+v %+v", c.LibraryLast, c.WindowState)
	}

	if _, err := s.Set(jsontext.Value(`{"showTips": false}`)); err != nil {
		t.Fatal(err)
	}
	m := stored(t, dir)
	if m["retired"] == nil || m["songsDir"] != "/charts" || m["showTips"] != false {
		t.Errorf("saved file = %v", m)
	}
}

func TestSetAppliesOnlyPresentKeys(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	s := config.New(dir, nil)
	set := func(patch string) model.AppConfig {
		t.Helper()
		c, err := s.Set(jsontext.Value(patch))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	set(`{"libraryLast": {"cwd": "a", "tool": "cleanup", "filtersOpen": true, "allSongs": true}, "extraFolders": ["/x", "/y"],
		"windowState": {"x": 1, "y": 2, "width": 3, "height": 4, "maximized": false}}`)

	c := set(`{"libraryLast": {"cwd": "b", "tool": null, "filtersOpen": false}, "windowState": null, "downloadVideos": false, "hotkeys": {}}`)
	if c.LibraryLast == nil || *c.LibraryLast != (model.LibraryLast{Cwd: "b"}) {
		t.Errorf("libraryLast was merged, not replaced: %+v", c.LibraryLast)
	}
	if c.WindowState != nil || c.DownloadVideos || !slices.Equal(c.ExtraFolders, []string{"/x", "/y"}) || c.Hotkeys.ToggleOverlay == "" {
		t.Errorf("got %+v", c)
	}
	if got := config.New(dir, nil).Get(); got.DownloadVideos || got.LibraryLast.Cwd != "b" {
		t.Errorf("not persisted: %+v", got)
	}

	if _, err := s.Set(jsontext.Value(`{"uiScale": "big"}`)); err == nil {
		t.Error("want an error for a value of the wrong type")
	}
}

func TestCopiesDoNotAlias(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := config.New(t.TempDir(), nil)
	folders := []string{"/a"}
	if _, err := s.Update(func(c *model.AppConfig) { c.ExtraFolders = folders }); err != nil {
		t.Fatal(err)
	}
	folders[0] = "/changed"
	s.Get().ExtraFolders[0] = "/changed"
	if got := s.Get().ExtraFolders[0]; got != "/a" {
		t.Errorf("store was changed through a copy: %s", got)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := s.Update(func(c *model.AppConfig) { c.RecordsPerPage++ }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := s.Get().RecordsPerPage; got != 33 {
		t.Errorf("recordsPerPage = %d, want 33", got)
	}
}

func TestResetKeepsPaths(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := config.New(t.TempDir(), nil)
	if _, err := s.Set(jsontext.Value(`{"songsDir": "/charts", "extraFolders": ["/x"], "chExePath": "/ch", "showTips": false,
		"hotkeys": {"toggleOverlay": "Alt+X"}}`)); err != nil {
		t.Fatal(err)
	}
	c, err := s.Reset()
	if err != nil {
		t.Fatal(err)
	}
	if c.SongsDir != "/charts" || c.CHExePath != "/ch" || len(c.ExtraFolders) != 1 || !c.ShowTips || c.Hotkeys.ToggleOverlay == "Alt+X" {
		t.Errorf("got %+v", c)
	}
}

func TestDetection(t *testing.T) {
	if !platform.IsLinux {
		t.Skip("uses the Linux locations")
	}
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	songs := filepath.Join(home, "Documents", "Clone Hero", "Songs")
	if err := os.MkdirAll(songs, 0o755); err != nil {
		t.Fatal(err)
	}
	onyx := filepath.Join(root, "native", "onyx-linux", "usr", "bin", "onyx")
	write(t, onyx, "")
	sevenZip := filepath.Join(root, "7zip")
	write(t, filepath.Join(sevenZip, "7zz"), "")
	dir := t.TempDir()
	write(t, filepath.Join(dir, "config.json"), `{"onyxPath": "/stale/onyx", "c3BinDir": "/stale/7z"}`)

	c := config.New(dir, []string{root}).Get()
	if c.SongsDir != songs || c.OnyxPath != onyx || c.C3BinDir != sevenZip {
		t.Errorf("detected songs %q, onyx %q, 7-Zip %q", c.SongsDir, c.OnyxPath, c.C3BinDir)
	}
}
