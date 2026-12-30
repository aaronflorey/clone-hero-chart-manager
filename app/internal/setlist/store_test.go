package setlist_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/setlist"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o666); err != nil {
		t.Fatal(err)
	}
}

func TestSetlistLifecycle(t *testing.T) {
	songs, documents, data := t.TempDir(), t.TempDir(), t.TempDir()
	one := filepath.Join(songs, "Pack", "Artist - One")
	two := filepath.Join(songs, "Two")
	write(t, filepath.Join(one, "notes.chart"), "abc")
	write(t, filepath.Join(two, "notes.mid"), "")
	store := setlist.New(documents, data, func() string { return songs })
	defer store.Flush()

	// A speed set in the game must survive adding more songs.
	file := filepath.Join(store.Dir(), "Mix.setlist")
	write(t, file, string(setlist.Encode([]setlist.Entry{{Hash: "900150983CD24FB0D6963F7D28E17F72", Speed: 150}})))
	got, err := store.Add("M/ix", []string{one, two, filepath.Join(songs, "none")})
	if err != nil || got.Added != 1 || got.Skipped != 1 || got.MissingHash != 1 || got.Total != 2 {
		t.Fatalf("add: %+v, %v", got, err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := "\xea\xec\x33\x01\x02\x00\x00\x00" +
		" 900150983CD24FB0D6963F7D28E17F72\x96\x00" +
		" D41D8CD98F00B204E9800998ECF8427E\x64\x00"
	if string(raw) != want {
		t.Fatalf("file %q", raw)
	}

	listed, err := store.Songs("Mix")
	if err != nil || len(listed) != 2 || listed[0].Artist != "Artist" || listed[0].Title != "One" || listed[0].Rel != "Pack/Artist - One" {
		t.Fatalf("songs: %+v, %v", listed, err)
	}

	// A deleted song keeps its last known name, also after a restart.
	if err := os.RemoveAll(one); err != nil {
		t.Fatal(err)
	}
	store.Flush()
	restarted := setlist.New(documents, data, func() string { return songs })
	defer restarted.Flush()
	listed, err = restarted.Songs("Mix")
	if err != nil || listed[0].Found || listed[0].Title != "One" || !listed[1].Found {
		t.Fatalf("after delete: %+v, %v", listed, err)
	}
	if tracks, err := restarted.Tracks("Mix"); err != nil || len(tracks) != 1 || tracks[0].Rel != "Two" {
		t.Fatalf("tracks: %+v, %v", tracks, err)
	}

	if err := store.Remove("Mix", []string{listed[0].Hash}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add("Other", nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to, err string }{
		{"Mix", "Other", "A setlist with that name already exists"},
		{"Gone", "New", "Setlist not found"},
		{"Mix", `<>`, "Invalid setlist name"},
	} {
		if err := store.Rename(tc.from, tc.to); err == nil || err.Error() != tc.err {
			t.Errorf("rename %s to %s: %v", tc.from, tc.to, err)
		}
	}
	if err := store.Rename("Mix", "../"+strings.Repeat("n", 200)); err != nil {
		t.Fatal(err)
	}
	list := store.List()
	if len(list) != 2 || list[0].Name != ".."+strings.Repeat("n", 98) || list[0].Count != 1 {
		t.Fatalf("list: %+v", list)
	}
}

func TestHashCacheFollowsTheNotesFile(t *testing.T) {
	song, data := t.TempDir(), t.TempDir()
	notes := filepath.Join(song, "notes.chart")
	write(t, notes, "abc")
	info, err := os.Stat(notes)
	if err != nil {
		t.Fatal(err)
	}
	store := setlist.New(t.TempDir(), data, func() string { return song })
	first, ok := store.SongHashCached(song)
	if !ok || first != "900150983CD24FB0D6963F7D28E17F72" {
		t.Fatalf("hash %q", first)
	}
	store.Flush()

	// Same size and time: the saved hash is used without reading the file.
	write(t, notes, "xyz")
	if err := os.Chtimes(notes, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	restarted := setlist.New(t.TempDir(), data, func() string { return song })
	defer restarted.Flush()
	if got, _ := restarted.SongHashCached(song); got != first {
		t.Errorf("not cached: %q", got)
	}
	write(t, notes, "longer")
	if got, _ := restarted.SongHashCached(song); got == first {
		t.Error("a changed file kept its hash")
	}
}
