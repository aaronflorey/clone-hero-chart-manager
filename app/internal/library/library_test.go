package library_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chartlevels"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/library"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/setlist"
)

type fixture struct {
	*library.Library
	t            *testing.T
	songs, trash string
	config       *config.Store
	// trashFailures makes the next trash calls fail.
	trashFailures int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{t: t, songs: filepath.Join(dir, "songs"), trash: filepath.Join(dir, "trash")}
	for _, d := range []string{f.songs, f.trash} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	data := filepath.Join(dir, "data")
	f.config = config.New(data, nil)
	f.set(map[string]any{"songsDir": f.songs})
	f.Library = library.New(library.Deps{
		Config:   f.config,
		Roots:    roots.New(f.config),
		Setlists: setlist.New(filepath.Join(dir, "docs"), data, func() string { return f.songs }),
		Levels:   chartlevels.NewCache(data),
		Trash: func(path string) error {
			if f.trashFailures > 0 {
				f.trashFailures--
				return errors.New("busy")
			}
			return os.Rename(path, filepath.Join(f.trash, filepath.Base(path)))
		},
		OpenPath:   func(string) error { return nil },
		Reveal:     func(string) {},
		CloseAudio: func(string) {},
	})
	return f
}

func (f *fixture) set(patch map[string]any) {
	f.t.Helper()
	data, err := json.Marshal(patch)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.config.Set(jsontext.Value(data)); err != nil {
		f.t.Fatal(err)
	}
}

// write creates files under dir; a name ending in "/" is a folder.
func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		err := os.MkdirAll(filepath.Dir(path), 0o755)
		if err == nil {
			if strings.HasSuffix(name, "/") {
				err = os.MkdirAll(path, 0o755)
			} else {
				err = os.WriteFile(path, []byte(content), 0o644)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// files lists the files below dir.
func files(t *testing.T, dir string) []string {
	t.Helper()
	out := []string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	slices.Sort(want)
	got := files(t, dir)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("files in %s:\n got %q\nwant %q", filepath.Base(dir), got, want)
	}
}

func TestInstallNamesAndNeverOverwrites(t *testing.T) {
	f := newFixture(t)
	source := t.TempDir()
	write(t, source, map[string]string{
		"a/song.ini": "[song]\nname = <b>Two</b>\nartist = Band\n", "a/notes.chart": "a",
		"b/notes.mid": "b",
	})
	write(t, f.songs, map[string]string{"Band - Two/notes.chart": "mine", "b/notes.chart": "mine"})

	if _, err := f.Install(source, model.SongResult{Artist: "Pack", Title: "Pack"}, "../Sub/.."); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, f.songs, "Band - Two/notes.chart", "b/notes.chart",
		"Sub/Band - Two/song.ini", "Sub/Band - Two/notes.chart", "Sub/b/notes.mid")

	if _, err := f.Install(source, model.SongResult{Artist: "Pack", Title: "Pack"}, ""); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"Band - Two (2)/notes.chart", "b (2)/notes.mid"} {
		if _, err := os.Stat(filepath.Join(f.songs, path)); err != nil {
			t.Error(err)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(f.songs, "Band - Two", "notes.chart")); string(got) != "mine" {
		t.Errorf("existing song overwritten: %q", got)
	}
}

func TestSourceGameFromIcon(t *testing.T) {
	f := newFixture(t)
	f.set(map[string]any{"folderTemplate": "{source}/{artist} - {title}"})
	source := t.TempDir()
	write(t, source, map[string]string{"x/song.ini": "[song]\nname = One\nartist = Band\nicon = GH3\n"})
	if _, err := f.Install(source, model.SongResult{Artist: "Band", Title: "One"}, ""); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	write(t, other, map[string]string{"x/song.ini": "[song]\nname = Two\nartist = Band\nicon = somecharter\n"})
	if _, err := f.Install(other, model.SongResult{Artist: "Band", Title: "Two"}, ""); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, f.songs, "Guitar Hero III/Band - One/song.ini", "Other/Band - Two/song.ini")

	scan, err := f.Scan("")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, song := range scan.Songs {
		got[song.Title] = song.Source
	}
	if want := map[string]string{"One": "Guitar Hero III", "Two": ""}; !maps.Equal(got, want) {
		t.Errorf("scanned sources = %q, want %q", got, want)
	}
}

func TestInstallLooseAndUnusableContent(t *testing.T) {
	f := newFixture(t)
	source := t.TempDir()
	write(t, source, map[string]string{"x.SNG": "new"})
	write(t, f.songs, map[string]string{"Art - Tit.sng": "old"})
	if _, err := f.Install(source, model.SongResult{Artist: "Art", Title: "Tit"}, ""); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, f.songs, "Art - Tit.sng", "Art - Tit (2).sng")

	ps3 := t.TempDir()
	write(t, ps3, map[string]string{"songs/x.mid_edat": ""})
	if _, err := f.Install(ps3, model.SongResult{}, ""); err == nil || !strings.HasPrefix(err.Error(), "This is raw Rock Band 3 PS3") {
		t.Errorf("PS3 content: %v", err)
	}
	other := t.TempDir()
	write(t, other, map[string]string{"b.txt": "", "a/c.txt": ""})
	if _, err := f.Install(other, model.SongResult{}, ""); err == nil || !strings.Contains(err.Error(), "\nFound files: a/c.txt, b.txt\n") {
		t.Errorf("unusable content: %v", err)
	}
}

func TestInstallOriginalName(t *testing.T) {
	file := filepath.Join(t.TempDir(), "download.tmp")
	if err := os.WriteFile(file, []byte("con"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ server, ext, want string }{
		{"my_song_rb3con", ".zip", "my_song_rb3con.zip"},
		{"my_song_rb3con", "_rb3con", "my_song_rb3con"},
		{"Track.rar", ".zip", "Track.rar"},
		{"download", ".zip", "A - T.zip"},
		{"uc.bin", ".zip", "A - T.zip"},
		{"12345", "_rb3con", "A - T_rb3con"},
		{"", ".zip", "A - T.zip"},
		{"../up:wards.zip", "", "..upwards.zip"},
		{"..\\up:wards", "", "A - T"},
	}
	for _, tt := range tests {
		f := newFixture(t)
		paths, err := f.InstallOriginal(file, tt.server, tt.ext, model.SongResult{Artist: "A", Title: "T"}, "")
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(f.songs, tt.want); len(paths) != 1 || paths[0] != want {
			t.Errorf("InstallOriginal(%q, %q) = %q, want %q", tt.server, tt.ext, paths, want)
		}
	}
}

func TestRootsAndOutsidePathsAreProtected(t *testing.T) {
	f := newFixture(t)
	extra := t.TempDir()
	write(t, extra, map[string]string{"keep.txt": ""})
	write(t, f.songs, map[string]string{"A/notes.chart": ""})
	info, err := f.AddExtraFolder(extra)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"", ".", "A/..", "::" + info.ID, "..", "::gone/x"} {
		if err := f.Trash(rel); err == nil {
			t.Errorf("Trash(%q) succeeded", rel)
		}
		if err := f.Move(rel, "A"); err == nil {
			t.Errorf("Move(%q) succeeded", rel)
		}
		if err := f.Rename(rel, "z"); err == nil {
			t.Errorf("Rename(%q) succeeded", rel)
		}
		if failed := f.RemoveSongs([]string{rel}); len(failed) != 1 {
			t.Errorf("RemoveSongs(%q) = %v", rel, failed)
		}
		if _, err := f.Relocate([]model.OrganizeMove{{From: rel, To: "y"}}); err == nil {
			t.Errorf("Relocate(%q) succeeded", rel)
		}
	}
	wantFiles(t, f.songs, "A/notes.chart")
	wantFiles(t, extra, "keep.txt")
}

func TestDelete(t *testing.T) {
	f := newFixture(t)
	write(t, f.songs, map[string]string{"A/x": "", "B/x": "", "C/x": ""})

	f.trashFailures = 4
	if err := f.Trash("A"); err != nil {
		t.Fatalf("trash after transient failures: %v", err)
	}
	f.trashFailures = 5
	if err := f.Trash("B"); err == nil || err.Error() != "busy" {
		t.Fatalf("trash that keeps failing: %v", err)
	}
	f.set(map[string]any{"deleteMode": "permanent"})
	if err := f.Trash("C"); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, f.songs, "B/x")
	wantFiles(t, f.trash, "A/x")
}

func TestMoveAndCopyNumberClashes(t *testing.T) {
	f := newFixture(t)
	write(t, f.songs, map[string]string{"s.sng": "1", "D/s.sng": "2", "Song/x": "3", "D/Song/x": "4"})
	for _, err := range []error{f.Copy("s.sng", "D"), f.Move("s.sng", "D"), f.Copy("Song", "D"), f.Move("Song", "D")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	wantFiles(t, f.songs, "D/s.sng", "D/s (2).sng", "D/s (3).sng", "D/Song/x", "D/Song (2)/x", "D/Song (3)/x")

	if err := f.Copy("D", "D/Song"); err == nil || err.Error() != "Cannot copy a folder into itself" {
		t.Errorf("copy into itself: %v", err)
	}
	if err := f.Move("D", "D/Song"); err == nil || err.Error() != "Cannot move a folder into itself" {
		t.Errorf("move into itself: %v", err)
	}
}

func TestCopyIntoItselfThroughALink(t *testing.T) {
	f := newFixture(t)
	write(t, f.songs, map[string]string{"A/x": ""})
	if err := os.Symlink(filepath.Join(f.songs, "A"), filepath.Join(f.songs, "alias")); err != nil {
		t.Skip("no symlinks:", err)
	}
	write(t, f.songs, map[string]string{"A/sub/y": ""})
	if err := os.Symlink(filepath.Join(f.songs, "A", "sub"), filepath.Join(f.songs, "deeper")); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"alias", "deeper"} {
		if err := f.Copy("A", target); err == nil || err.Error() != "Cannot copy a folder into itself" {
			t.Errorf("Copy to %s = %v", target, err)
		}
	}
}

func TestInstallFollowsLinksToSongs(t *testing.T) {
	for name, tc := range map[string]struct {
		links map[string]string
		root  string
	}{
		"link before the song": {map[string]string{"best": "p/z/deep/S"}, ""},
		"first found too deep": {map[string]string{"p/a/b/c/d/l": "../../../../z"}, ""},
		"the source is a link": {map[string]string{"root": "p/z/deep/S"}, "root"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			source := t.TempDir()
			write(t, source, map[string]string{"p/z/deep/S/notes.chart": "S", "p/a/b/c/d/readme.txt": ""})
			for link, target := range tc.links {
				if err := os.Symlink(filepath.FromSlash(target), filepath.Join(source, filepath.FromSlash(link))); err != nil {
					t.Skip("no symlinks:", err)
				}
			}
			installed, err := f.Install(filepath.Join(source, tc.root), model.SongResult{Artist: "A", Title: "T"}, "")
			if err != nil || len(installed) != 1 {
				t.Fatalf("Install = %v, %v", installed, err)
			}
			if got, err := os.ReadFile(filepath.Join(installed[0], "notes.chart")); err != nil || string(got) != "S" {
				t.Errorf("notes %q, %v", got, err)
			}
		})
	}
}

func TestInstallTakesASongManyLinksLeadToOnce(t *testing.T) {
	f := newFixture(t)
	source := t.TempDir()
	write(t, source, map[string]string{"pack/song/notes.chart": ""})
	for _, link := range []string{"a", "b"} {
		if err := os.Symlink("pack", filepath.Join(source, link)); err != nil {
			t.Skip("no symlinks:", err)
		}
	}
	installed, err := f.Install(source, model.SongResult{}, "")
	if err != nil || len(installed) != 1 {
		t.Errorf("Install = %v, %v", installed, err)
	}
}

// otherDrive is a folder on another file system than f.songs.
func otherDrive(t *testing.T, f *fixture) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("needs /dev/shm")
	}
	dir, err := os.MkdirTemp("/dev/shm", "library-test-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	probe := filepath.Join(f.songs, "probe")
	write(t, f.songs, map[string]string{"probe": ""})
	defer os.Remove(probe)
	if err := os.Rename(probe, filepath.Join(dir, "probe")); !errors.Is(err, syscall.EXDEV) {
		t.Skip("/dev/shm is on the same file system")
	}
	return dir
}

func TestAcrossDrives(t *testing.T) {
	f := newFixture(t)
	other := otherDrive(t, f)
	info, err := f.AddExtraFolder(other)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.songs, map[string]string{"A/sub/x": "a", "B/x": "b"})

	if err := f.Move("A", "::"+info.ID); err != nil {
		t.Fatal(err)
	}
	// The original of a cross-drive move goes where deleted items go.
	wantFiles(t, f.trash, "A/sub/x")

	quarantine := filepath.Join(other, "q")
	write(t, other, map[string]string{"q/": ""})
	if err := f.MoveOut([]string{"B"}, quarantine); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, other, "A/sub/x", "q/B/x")
	wantFiles(t, f.songs)
	wantFiles(t, f.trash, "A/sub/x")
}

func TestRelocate(t *testing.T) {
	f := newFixture(t)
	write(t, f.songs, map[string]string{
		"Sab/notes.chart": "1", "Sab/.DS_Store": "",
		"Old/Sab/notes.chart": "2", "Old/desktop.ini": "",
		"Busy/notes.chart": "3", "Taken/notes.chart": "4",
		"Keep/Song/notes.chart": "5", "Keep/cover.png": "",
	})
	result, err := f.Relocate([]model.OrganizeMove{
		{From: "Sab", To: "Sab/Sab"},
		{From: "Old/Sab", To: "Sab/Sab (2)"},
		{From: "Busy", To: "Taken"},
		{From: "Keep/Song", To: "New/Song"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Moved) != 3 || len(result.Failed) != 1 || result.Failed[0].Rel != "Busy" || result.Failed[0].Error != "An item with that name already exists" {
		t.Errorf("result = %+v", result)
	}
	// Folders left with only system junk go; others stay.
	wantFiles(t, f.songs, "Sab/Sab/notes.chart", "Sab/Sab/.DS_Store", "Sab/Sab (2)/notes.chart",
		"Busy/notes.chart", "Taken/notes.chart", "New/Song/notes.chart", "Keep/cover.png")
	if _, err := os.Stat(filepath.Join(f.songs, "Old")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("emptied folder left: %v", err)
	}
}

func TestRelocatePutsBackWhatSteppedAside(t *testing.T) {
	f := newFixture(t)
	write(t, f.songs, map[string]string{"A/notes.chart": "a", "B/notes.chart": "b", "blocker": "file"})
	// "A" steps aside to become a folder for "B", but cannot go into a file.
	result, err := f.Relocate([]model.OrganizeMove{{From: "B", To: "A/B"}, {From: "A", To: "blocker/x"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Failed) != 1 || result.Failed[0].Rel != "A" {
		t.Fatalf("result = %+v", result)
	}
	wantFiles(t, f.songs, "A/B/notes.chart", "A (2)/notes.chart", "blocker")
}

func TestReplaceBroken(t *testing.T) {
	f := newFixture(t)
	write(t, f.songs, map[string]string{
		"S/song.ogg": "", "S (2)/song.ogg": "", "S (2)/notes.chart": "new",
		"Fixed/song.ogg": "", "Fixed/notes.chart": "", "Fixed (2)/notes.chart": "",
	})
	got, err := f.ReplaceBroken("S", filepath.Join(f.songs, "S (2)"))
	if err != nil || got != "S" {
		t.Fatalf("ReplaceBroken = %q, %v", got, err)
	}
	got, err = f.ReplaceBroken("Fixed", filepath.Join(f.songs, "Fixed (2)"))
	if err != nil || got != "Fixed (2)" {
		t.Fatalf("ReplaceBroken of a repaired song = %q, %v", got, err)
	}
	wantFiles(t, f.songs, "S/song.ogg", "S/notes.chart", "Fixed/song.ogg", "Fixed/notes.chart", "Fixed (2)/notes.chart")
}

func TestScanKeepsPacksTogether(t *testing.T) {
	f := newFixture(t)
	write(t, f.songs, map[string]string{
		"Pack/song.ini": "[song]\nname=pack\n", "Pack/Art - In/notes.chart": "",
		".Trash-1000/x/notes.chart": "", "l.sng": "bad",
	})
	scan, err := f.Scan("")
	if err != nil {
		t.Fatal(err)
	}
	var songs []string
	for _, s := range scan.Songs {
		songs = append(songs, s.Rel)
	}
	slices.Sort(songs)
	slices.Sort(scan.Others)
	if want := []string{"Pack/Art - In", "l.sng"}; !slices.Equal(songs, want) {
		t.Errorf("songs = %q, want %q", songs, want)
	}
	if want := []string{"Pack", "Pack/song.ini"}; !slices.Equal(scan.Others, want) {
		t.Errorf("others = %q, want %q", scan.Others, want)
	}
}

func TestDuplicatesAndExisting(t *testing.T) {
	f := newFixture(t)
	write(t, f.songs, map[string]string{
		"A - T/notes.chart":   "same",
		"D/A - T/notes.chart": "same",
		"D/copy/song.ini":     "[song]\nname = <b>T</b>\nartist = A\n", "D/copy/notes.chart": "other",
		"D/A - T (2x Bass Pedal)/notes.chart": "same2",
	})
	var got []string
	for _, g := range f.FindDuplicates(nil) {
		var rels []string
		for _, s := range g.Songs {
			rels = append(rels, s.Rel)
		}
		got = append(got, string(g.Reason)+": "+strings.Join(rels, ", "))
	}
	want := []string{"identical: A - T, D/A - T", "same-song: A - T, D/A - T, D/copy"}
	if !slices.Equal(got, want) {
		t.Errorf("FindDuplicates = %q, want %q", got, want)
	}

	existing, err := f.FindExisting([]string{"A - T"}, "D")
	if err != nil {
		t.Fatal(err)
	}
	if len(existing) != 1 || existing[0].Match != "A - T" || existing[0].Kind != model.ExistingIdentical {
		t.Errorf("FindExisting = %+v", existing)
	}
}

func TestAlbumThumbs(t *testing.T) {
	f := newFixture(t)
	var art bytes.Buffer
	if err := png.Encode(&art, image.NewRGBA(image.Rect(0, 0, 40, 10))); err != nil {
		t.Fatal(err)
	}
	// PNG content under a .jpg name is shown; other formats are not.
	write(t, f.songs, map[string]string{"A/album.jpg": art.String(), "B/album.webp": "RIFF....WEBP"})
	got := f.AlbumThumbs([]string{"A", "B", "../x"})
	if got["B"] != nil || got["../x"] != nil || got["A"] == nil {
		t.Fatalf("AlbumThumbs = %v", got)
	}
	data, ok := strings.CutPrefix(*got["A"], "data:image/jpeg;base64,")
	if !ok {
		t.Fatalf("not a JPEG data URI: %s", *got["A"])
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		t.Fatal(err)
	}
	img, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "jpeg" || img.Width != 112 || img.Height != 112 {
		t.Errorf("thumbnail %s %dx%d, %v", format, img.Width, img.Height, err)
	}
}

func TestOwnedSongsFollowChanges(t *testing.T) {
	f := newFixture(t)
	write(t, f.songs, map[string]string{"Band - One/notes.chart": ""})
	if got := f.OwnedFolders("Band", "One"); len(got) != 1 {
		t.Fatalf("OwnedFolders = %q", got)
	}
	if err := f.Trash("Band - One"); err != nil {
		t.Fatal(err)
	}
	if got := f.OwnedKeys(); len(got) != 0 {
		t.Errorf("OwnedKeys after delete = %q", got)
	}
}

func TestCopyLeavesDanglingLinksAlone(t *testing.T) {
	f := newFixture(t)
	outside := filepath.Join(t.TempDir(), "gone")
	write(t, f.songs, map[string]string{"a.txt": "new", "D/": ""})
	if err := os.Symlink(outside, filepath.Join(f.songs, "D", "a.txt")); err != nil {
		t.Skip("no symlinks:", err)
	}
	if err := f.Copy("a.txt", "D"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(outside); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("copy wrote through the link: %v", err)
	}
	wantFiles(t, f.songs, "a.txt", "D/a.txt", "D/a (2).txt")
}

func TestConcurrentCopiesDoNotMerge(t *testing.T) {
	f := newFixture(t)
	const n = 8
	for i := range n {
		src := string(rune('a' + i))
		write(t, f.songs, map[string]string{src + "/Song/" + src: strings.Repeat(src, 1<<20), "D/": ""})
	}
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if err := f.Copy(string(rune('a'+i))+"/Song", "D"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	entries, err := os.ReadDir(filepath.Join(f.songs, "D"))
	if err != nil || len(entries) != n {
		t.Fatalf("copies = %d, %v; want %d", len(entries), err, n)
	}
}

// sngFile is a .sng container holding one file.
func sngFile(name, content string) string {
	le := binary.LittleEndian
	b := append([]byte("SNGPKG"), 1, 0, 0, 0)
	b = append(b, make([]byte, 16)...) // mask
	b = le.AppendUint64(le.AppendUint64(b, 8), 0)
	table := append([]byte{byte(len(name))}, name...)
	table = le.AppendUint64(le.AppendUint64(table, uint64(len(content))), 0)
	b = le.AppendUint64(le.AppendUint64(b, uint64(8+len(table))), 1)
	b = le.AppendUint64(append(b, table...), uint64(len(content)))
	for i := range len(content) {
		b = append(b, content[i]^byte(i))
	}
	return string(b)
}

func TestUnpackSNGKeepsTheFolderItsNameIsCleanedInto(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the file name cannot exist there")
	}
	f := newFixture(t)
	write(t, f.songs, map[string]string{"a_b/notes.chart": "mine", "a:b.sng": sngFile("notes.chart", "new")})
	rel, err := f.UnpackSNG(t.Context(), "a:b.sng")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(f.songs, "a_b", "notes.chart")); string(got) != "mine" || rel == "a_b" {
		t.Errorf("existing song replaced: %q, unpacked to %q", got, rel)
	}
}

func TestReplaceBrokenKeepsAReplacementInsideIt(t *testing.T) {
	f := newFixture(t)
	write(t, f.songs, map[string]string{"Artist/stray.ogg": "", "Artist/Title/notes.chart": "new"})
	got, err := f.ReplaceBroken("Artist", filepath.Join(f.songs, "Artist", "Title"))
	if err != nil || got != "Artist/Title" {
		t.Fatalf("ReplaceBroken = %q, %v", got, err)
	}
	wantFiles(t, f.songs, "Artist/stray.ogg", "Artist/Title/notes.chart")
}

func TestInstalledSongsKeepTheAudioTheirLinksLeadTo(t *testing.T) {
	f := newFixture(t)
	source := t.TempDir()
	write(t, source, map[string]string{"pack/A/notes.chart": "", "pack/A/real.ogg": "A", "pack/B/notes.chart": ""})
	for link, target := range map[string]string{"pack/A/song.ogg": "real.ogg", "pack/B/song.ogg": "../A/real.ogg"} {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(source, filepath.FromSlash(link))); err != nil {
			t.Skip("no symlinks:", err)
		}
	}
	installed, err := f.Install(source, model.SongResult{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(source); err != nil {
		t.Fatal(err)
	}
	for _, folder := range installed {
		if got, err := os.ReadFile(filepath.Join(folder, "song.ogg")); err != nil || string(got) != "A" {
			t.Errorf("%s: audio %q, %v", folder, got, err)
		}
	}
}

func TestCrossDriveMoveKeepsLinksWithinTheFolder(t *testing.T) {
	f := newFixture(t)
	other := otherDrive(t, f)
	info, err := f.AddExtraFolder(other)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.songs, map[string]string{"A/real.ogg": "A", "A/sub/x": ""})
	for link, target := range map[string]string{"A/song.ogg": "real.ogg", "A/sub/up.ogg": "../real.ogg"} {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(f.songs, filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Move("A", "::"+info.ID); err != nil {
		t.Fatal(err)
	}
	// The trash is where the original went.
	if err := os.RemoveAll(f.trash); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"song.ogg", "sub/up.ogg"} {
		if got, err := os.ReadFile(filepath.Join(other, "A", filepath.FromSlash(name))); err != nil || string(got) != "A" {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}
