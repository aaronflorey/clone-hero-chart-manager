package roots_test

import (
	"path/filepath"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
)

func TestPaths(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := t.TempDir()
	songs, extra := filepath.Join(base, "Songs"), filepath.Join(base, "Archive")
	store := config.New(t.TempDir(), nil)
	if _, err := store.Update(func(c *model.AppConfig) {
		c.SongsDir, c.ExtraFolders = songs, []string{extra}
	}); err != nil {
		t.Fatal(err)
	}
	r := roots.New(store)
	id := "::" + roots.FolderID(extra)

	for rel, want := range map[string]string{
		"":                songs,
		"Rock/One":        filepath.Join(songs, "Rock", "One"),
		"Rock/../Pop":     filepath.Join(songs, "Pop"),
		"..Band":          filepath.Join(songs, "..Band"),
		id:                extra,
		id + "/Rock/Song": filepath.Join(extra, "Rock", "Song"),
	} {
		got, err := r.Resolve(rel)
		if err != nil || got.Abs != want || (got.Extra != nil) != (got.Base == extra) {
			t.Errorf("Resolve(%q) = %+v, %v; want %s", rel, got, err, want)
			continue
		}
		back, err := r.Rel(got.Abs)
		if err != nil {
			t.Errorf("Rel(%q): %v", got.Abs, err)
		} else if again, err := r.Resolve(back); err != nil || again.Abs != want {
			t.Errorf("Rel(%q) = %q, which does not lead back", got.Abs, back)
		}
	}

	for rel, message := range map[string]string{
		"..":                "Path is outside the library",
		"../Songs2":         "Path is outside the library",
		"/etc/passwd":       "Path is outside the library", // betterleaks:allow
		id + "/../Songs":    "Path is outside the library",
		"::deadbeef/a":      "This folder is no longer in your list",
		id + "//etc/passwd": "Path is outside the library", // betterleaks:allow
	} {
		if got, err := r.Resolve(rel); err == nil || err.Error() != message {
			t.Errorf("Resolve(%q) = %+v, %v; want %q", rel, got, err, message)
		}
	}

	sibling := songs + "2"
	if _, err := r.Rel(sibling); err == nil || r.Contains(sibling) {
		t.Error("a sibling with the same prefix is not in the library")
	}
	if !r.IsRoot(songs+"/") || !r.IsRoot(extra) || r.IsRoot(filepath.Join(songs, "Rock")) {
		t.Error("IsRoot is wrong")
	}
}
