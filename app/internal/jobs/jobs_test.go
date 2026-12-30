package jobs_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chartlevels"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/fetch"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/jobs"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/library"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/setlist"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sevenziptest"
)

type fixture struct {
	t       *testing.T
	m       *jobs.Manager
	config  *config.Store
	songs   string
	temp    string
	server  *httptest.Server
	mu      sync.Mutex
	files   map[string][]byte
	updates []model.DownloadJob
	changed chan struct{}
	// Requests for a path under /hold/ are announced here and never finish.
	held chan string
}

// rewrite sends every request to the test server, whatever host it names.
type rewrite struct{ host string }

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	to := req.Clone(req.Context())
	to.URL.Scheme, to.URL.Host = "http", r.host
	res, err := http.DefaultTransport.RoundTrip(to)
	if res != nil {
		res.Request = req
	}
	return res, err
}

// newFixture is a queue installing into a real library. onyx is the shell
// script standing in for the converter.
func newFixture(t *testing.T, onyx string) *fixture {
	t.Helper()
	f := &fixture{
		t: t, songs: t.TempDir(), temp: t.TempDir(), files: map[string][]byte{},
		changed: make(chan struct{}, 1), held: make(chan string, 16),
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	onyxPath := filepath.Join(t.TempDir(), "onyx")
	if err := os.WriteFile(onyxPath, []byte("#!/bin/sh\n"+onyx), 0o755); err != nil {
		t.Fatal(err)
	}
	// Everything temporary of the jobs goes to a folder that can be inspected.
	t.Setenv("TMPDIR", f.temp)

	data := t.TempDir()
	f.config = config.New(data, nil)
	f.set(func(c *model.AppConfig) {
		c.SongsDir, c.OnyxPath, c.C3BinDir, c.MaxConcurrentDownloads = f.songs, onyxPath, sevenziptest.Find(t), 4
	})
	levels := chartlevels.NewCache(data)
	setlists := setlist.New(t.TempDir(), data, func() string { return f.songs })
	lib := library.New(library.Deps{
		Config: f.config, Roots: roots.New(f.config), Setlists: setlists, Levels: levels,
		Trash: os.RemoveAll, OpenPath: func(string) error { return nil },
		Reveal: func(string) {}, CloseAudio: func(string) {},
	})
	f.m = jobs.New(context.Background(), jobs.Options{
		Config:    f.config,
		Fetch:     fetch.NewDownloader(rewrite{strings.TrimPrefix(f.server.URL, "http://")}),
		Converter: fetch.NewConverter(f.config),
		Library:   lib,
		OnUpdate: func(j model.DownloadJob) {
			f.mu.Lock()
			f.updates = append(f.updates, j)
			f.mu.Unlock()
			select {
			case f.changed <- struct{}{}:
			default:
			}
		},
	})
	t.Cleanup(f.m.Close)
	return f
}

func (f *fixture) serve(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if strings.HasPrefix(path, "/hold/") {
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte("PK"))
		w.(http.Flusher).Flush()
		f.held <- path
		<-r.Context().Done()
		return
	}
	if id := r.URL.Query().Get("id"); id != "" {
		path = "/" + id
	}
	f.mu.Lock()
	data, ok := f.files[path]
	f.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(data)
}

func (f *fixture) set(change func(*model.AppConfig)) {
	f.t.Helper()
	if _, err := f.config.Update(change); err != nil {
		f.t.Fatal(err)
	}
}

// song serves data and returns a song downloading it.
func (f *fixture) song(name string, data []byte) model.SongResult {
	f.mu.Lock()
	f.files["/"+name] = data
	f.mu.Unlock()
	link := f.server.URL + "/" + (&url.URL{Path: name}).EscapedPath()
	return model.SongResult{Key: name, Artist: "Artist", Title: "Title", DownloadURL: &link}
}

func (f *fixture) history(id string) []model.DownloadJob {
	f.mu.Lock()
	defer f.mu.Unlock()
	var of []model.DownloadJob
	for _, u := range f.updates {
		if u.ID == id {
			of = append(of, u)
		}
	}
	return of
}

// wait returns the update that satisfies ok.
func (f *fixture) wait(id string, ok func(model.DownloadJob) bool) model.DownloadJob {
	f.t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		for _, u := range f.history(id) {
			if ok(u) {
				return u
			}
		}
		select {
		case <-f.changed:
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			f.t.Fatalf("waiting for job %s: %+v", id, f.history(id))
		}
	}
}

func (f *fixture) end(id string) model.DownloadJob {
	f.t.Helper()
	return f.wait(id, func(j model.DownloadJob) bool {
		return j.Stage == model.StageDone || j.Stage == model.StageError || j.Stage == model.StageCanceled
	})
}

// steps are the distinct "stage message" pairs a job went through.
func (f *fixture) steps(id string) []string {
	var steps []string
	for _, u := range f.history(id) {
		steps = append(steps, strings.TrimSpace(string(u.Stage)+" "+u.Message))
	}
	return slices.Compact(steps)
}

// noLeftovers checks that the finished jobs left nothing in the temp folder.
func (f *fixture) noLeftovers() {
	f.t.Helper()
	f.m.Close()
	left, err := os.ReadDir(f.temp)
	if err != nil || len(left) != 0 {
		f.t.Errorf("left in the temp folder: %v %v", left, err)
	}
}

func tree(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			files = append(files, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func zipped(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		out, err := w.Create(files[i])
		if err == nil {
			_, err = out.Write([]byte(files[i+1]))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// sngFile is a .sng container with an all-zero mask, holding one file.
func sngFile(name, content string) []byte {
	le := binary.LittleEndian
	var mask [16]byte
	out := append(le.AppendUint32([]byte("SNGPKG"), 1), mask[:]...)
	out = le.AppendUint64(le.AppendUint64(out, 8), 0) // no tags
	out = le.AppendUint64(le.AppendUint64(out, uint64(8+1+len(name)+16)), 1)
	out = append(append(out, byte(len(name))), name...)
	out = le.AppendUint64(le.AppendUint64(out, uint64(len(content))), 0)
	out = le.AppendUint64(out, uint64(len(content)))
	for i := range len(content) {
		out = append(out, content[i]^byte(i))
	}
	return out
}

const onyxOK = `if [ "$1" = import ]; then
	mkdir "$4" && : > "$4/song.yml"
else
	echo "Writing audio"
	mkdir "$6" && printf '[song]\nname=Converted\nartist=Onyx\n' > "$6/song.ini" && : > "$6/notes.mid"
fi`

func needShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for Onyx is a shell script")
	}
}

func TestPipeline(t *testing.T) {
	needShell(t)
	const convert = "converting Converting Rock Band audio — this can take a few minutes…"
	download := []string{"queued", "downloading Downloading…", "extracting Extracting…"}
	con := "CON data"
	for _, test := range []struct {
		name  string
		file  string
		data  func(*testing.T) []byte
		setup func(*fixture, *model.SongResult)
		steps []string
		last  string // error or done message
		tree  []string
	}{
		{
			name: "archive without its video", file: "a.zip",
			data: func(t *testing.T) []byte {
				return zipped(t, "x/song.ini", "[song]", "x/notes.chart", "c", "x/video.MP4", "v")
			},
			setup: func(f *fixture, _ *model.SongResult) {
				f.set(func(c *model.AppConfig) { c.DownloadVideos = false })
			},
			steps: append(slices.Clone(download), "installing Installing into library…", "done Done (1 song)"),
			tree:  []string{"Artist - Title/notes.chart", "Artist - Title/song.ini"},
		},
		{
			name: "pack keeping videos", file: "a.zip",
			data: func(t *testing.T) []byte {
				return zipped(t, "one/song.ini", "[song]", "one/video.mp4", "v", "two/song.ini", "[song]")
			},
			setup: func(f *fixture, _ *model.SongResult) {
				f.set(func(c *model.AppConfig) { c.DownloadVideos = true })
			},
			steps: append(slices.Clone(download), "installing Installing into library…", "done Done (2 songs)"),
			tree:  []string{"one/song.ini", "one/video.mp4", "two/song.ini"},
		},
		{
			name: "package in an archive is converted", file: "a.zip",
			data: func(t *testing.T) []byte { return zipped(t, "a_rb3con", con, "b.con", con) },
			steps: append(slices.Clone(download), convert, "converting Importing CON…",
				"converting Generating chart and audio…", "converting Writing audio", "converting Importing CON…",
				"converting Generating chart and audio…", "converting Writing audio",
				"installing Installing into library…", "done Done (2 songs)"),
			tree: []string{"Onyx - Converted/notes.mid", "Onyx - Converted/song.ini", "Onyx - Converted (2)/notes.mid", "Onyx - Converted (2)/song.ini"},
		},
		{
			name: "originals found in an archive", file: "a.zip",
			data: func(t *testing.T) []byte { return zipped(t, "first.con", con, "second.con", con) },
			setup: func(f *fixture, _ *model.SongResult) {
				f.set(func(c *model.AppConfig) { c.RBFormat = model.RBOriginal })
			},
			steps: append(slices.Clone(download), "installing Saving original file…", "done Done (2 original files)"),
			tree:  []string{"first.con", "second.con"},
		},
		{
			name: "original package", file: "Some_Song_rb3con",
			data: func(*testing.T) []byte { return []byte(con) },
			setup: func(f *fixture, _ *model.SongResult) {
				f.set(func(c *model.AppConfig) { c.RBFormat = model.RBOriginal })
			},
			steps: []string{"queued", "downloading Downloading…", "installing Saving original file…", "done Done (original file)"},
			tree:  []string{"Some_Song_rb3con"},
		},
		{
			name: "DTXMania", file: "a.zip",
			data: func(t *testing.T) []byte { return zipped(t, "s/a.dtx", "d") },
			steps: append(slices.Clone(download), "converting Converting DTXMania song — this can take a few minutes…",
				"converting Importing DTX…", "converting Generating chart and audio…", "converting Writing audio",
				"installing Installing into library…", "done Done (1 song)"),
			tree: []string{"Artist - Title/notes.mid", "Artist - Title/song.ini"},
		},
		{
			name: "sng unpacked", file: "a.sng",
			data:  func(*testing.T) []byte { return sngFile("notes.chart", "chart") },
			steps: []string{"queued", "downloading Downloading…", "extracting Unpacking .sng…", "installing Installing into library…", "done Done (1 song)"},
			tree:  []string{"Artist - Title/notes.chart", "Artist - Title/song.ini"},
		},
		{
			name: "sng kept", file: "a.sng",
			data: func(*testing.T) []byte { return sngFile("notes.chart", "chart") },
			setup: func(f *fixture, _ *model.SongResult) {
				f.set(func(c *model.AppConfig) { c.EncoreFormat = model.EncoreSNG })
			},
			steps: []string{"queued", "downloading Downloading…", "installing Installing into library…", "done Done (1 song)"},
			tree:  []string{"Artist - Title.sng"},
		},
		{
			name: "web page", file: "a.zip",
			data:  func(*testing.T) []byte { return []byte("  <!DOCTYPE html><p>no") },
			steps: []string{"queued", "downloading Downloading…", "error Downloading…"},
			last:  "The link returned a web page, not a song file. Open the page in your browser to download it manually.",
		},
		{
			name: "official DLC",
			setup: func(_ *fixture, s *model.SongResult) {
				link := "https://marketplace.xbox.com/x"
				s.DownloadURL = &link
			},
			steps: []string{"queued", "error"},
			last:  "This is official DLC (Xbox Marketplace link) — cannot be downloaded.",
		},
		{
			name:  "no link",
			setup: func(_ *fixture, s *model.SongResult) { s.DownloadURL = nil },
			steps: []string{"queued", "error"},
			last:  "Missing download link",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if slices.Contains(test.steps, "extracting Extracting…") && sevenziptest.Find(t) == "" {
				t.Skip("7-Zip is not installed")
			}
			f := newFixture(t, onyxOK)
			var data []byte
			if test.data != nil {
				data = test.data(t)
			}
			song := f.song(test.file, data)
			if test.setup != nil {
				test.setup(f, &song)
			}
			id := f.m.Enqueue(song, "", model.EnqueueOptions{})
			end := f.end(id)
			if got := f.steps(id); !slices.Equal(got, test.steps) {
				t.Errorf("steps %q", got)
			}
			if end.Error != test.last {
				t.Errorf("error %q", end.Error)
			}
			if end.Stage == model.StageDone && (end.Progress != 1 || !strings.HasPrefix(end.InstallPath, f.songs)) {
				t.Errorf("done %+v", end)
			}
			if got := tree(t, f.songs); !slices.Equal(got, test.tree) {
				t.Errorf("installed %q", got)
			}
			f.noLeftovers()
		})
	}
}

func TestDriveFolder(t *testing.T) {
	f := newFixture(t, "")
	f.song("drive/folders/ROOT", []byte(`<div data-id="ini" aria-label="song.ini Text"></div>`))
	f.song("ini", []byte("[song]"))
	link := "https://drive.google.com/drive/folders/ROOT"
	id := f.m.Enqueue(model.SongResult{Artist: "A", Title: "T", DownloadURL: &link}, "Sub", model.EnqueueOptions{})
	f.end(id)
	want := []string{
		"queued", "downloading Downloading Google Drive folder…", "downloading Downloading song.ini",
		"installing Installing into library…", "done Done (1 song)",
	}
	if got := f.steps(id); !slices.Equal(got, want) {
		t.Errorf("steps %q", got)
	}
	if got := tree(t, f.songs); !slices.Equal(got, []string{"Sub/A - T/song.ini"}) {
		t.Errorf("installed %q", got)
	}
}

func TestProgressIsThrottled(t *testing.T) {
	f := newFixture(t, "")
	id := f.m.Enqueue(f.song("big.zip", bytes.Repeat([]byte("x"), 8<<20)), "", model.EnqueueOptions{})
	f.end(id)
	last := -1
	for _, u := range f.history(id) {
		if u.Stage != model.StageDownloading {
			continue
		}
		// The first update only announces the stage, at 0.
		percent := int(u.Progress * 100)
		if percent == last && percent != 0 {
			t.Fatalf("two updates at %d%%", percent)
		}
		last = percent
	}
	if n := len(f.history(id)); n > 105 {
		t.Errorf("%d updates", n)
	}
}

func TestCancel(t *testing.T) {
	needShell(t)
	t.Run("downloading, queued and finished", func(t *testing.T) {
		f := newFixture(t, "")
		f.set(func(c *model.AppConfig) { c.MaxConcurrentDownloads = 1 })
		link := f.server.URL + "/hold/a.zip"
		running := f.m.Enqueue(model.SongResult{DownloadURL: &link}, "", model.EnqueueOptions{})
		queued := f.m.Enqueue(model.SongResult{DownloadURL: &link}, "", model.EnqueueOptions{})
		<-f.held
		f.m.Cancel(queued)
		f.m.Cancel(running)
		for _, id := range []string{queued, running} {
			if end := f.end(id); end.Stage != model.StageCanceled || end.Message != "Canceled" || end.Progress != -1 || end.Error != "" {
				t.Errorf("end %+v", end)
			}
		}
		if got := f.steps(queued); !slices.Equal(got, []string{"queued", "canceled Canceled"}) {
			t.Errorf("queued job: %q", got)
		}
		before := len(f.history(running))
		f.m.Cancel(running)
		f.m.CancelAll()
		f.noLeftovers()
		if after := len(f.history(running)); after != before {
			t.Errorf("a finished job was updated again")
		}
	})
	t.Run("converting", func(t *testing.T) {
		started := filepath.Join(t.TempDir(), "started")
		f := newFixture(t, `: > '`+started+`'; exec sleep 60`)
		id := f.m.Enqueue(f.song("a.con", []byte("CON data")), "", model.EnqueueOptions{})
		f.wait(id, func(j model.DownloadJob) bool { return j.Message == "Importing CON…" })
		for _, err := os.Stat(started); err != nil; _, err = os.Stat(started) {
			time.Sleep(time.Millisecond)
		}
		f.m.Cancel(id)
		if end := f.end(id); end.Stage != model.StageCanceled {
			t.Errorf("end %+v", end)
		}
		f.noLeftovers()
		if got := tree(t, f.songs); len(got) != 0 {
			t.Errorf("installed %q", got)
		}
	})
	t.Run("close", func(t *testing.T) {
		f := newFixture(t, "")
		f.set(func(c *model.AppConfig) { c.MaxConcurrentDownloads = 1 })
		link := f.server.URL + "/hold/a.zip"
		a := f.m.Enqueue(model.SongResult{DownloadURL: &link}, "", model.EnqueueOptions{})
		b := f.m.Enqueue(model.SongResult{DownloadURL: &link}, "", model.EnqueueOptions{})
		<-f.held
		f.noLeftovers()
		// Close returns with every update delivered.
		for _, id := range []string{a, b} {
			history := f.history(id)
			if history[len(history)-1].Stage != model.StageCanceled {
				t.Errorf("history %+v", history)
			}
		}
	})
}

func TestConcurrencyFollowsTheSetting(t *testing.T) {
	f := newFixture(t, "")
	f.set(func(c *model.AppConfig) { c.MaxConcurrentDownloads = 1 })
	link := f.server.URL + "/hold/a.zip"
	enqueue := func() { f.m.Enqueue(model.SongResult{DownloadURL: &link}, "", model.EnqueueOptions{}) }
	queued := func() (n int) {
		for _, j := range f.m.All() {
			if j.Stage == model.StageQueued {
				n++
			}
		}
		return n
	}
	for range 3 {
		enqueue()
	}
	<-f.held
	if got := queued(); got != 2 {
		t.Fatalf("limit 1: %d queued", got)
	}
	// A raised limit counts from the next change of the queue; 4 is the most.
	f.set(func(c *model.AppConfig) { c.MaxConcurrentDownloads = 99 })
	for range 3 {
		enqueue()
	}
	for range 3 {
		<-f.held
	}
	if got := queued(); got != 2 {
		t.Errorf("limit 4: %d queued", got)
	}
}

func TestLocalBatch(t *testing.T) {
	if sevenziptest.Find(t) == "" {
		t.Skip("7-Zip is not installed")
	}
	f := newFixture(t, "")
	f.set(func(c *model.AppConfig) { c.DownloadVideos = false })
	drop := t.TempDir()
	write := func(path string, data []byte) string {
		path = filepath.Join(drop, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("packs/deep/Band - Song.zip", zipped(t, "notes.chart", "c", "video.mp4", "v"))
	write("Mr. Big - To Be With You/notes.chart", []byte("c"))
	page := write("page.chart", []byte("<html>"))

	ids := f.m.EnqueueLocalBatch([]string{
		filepath.Join(drop, "packs"), filepath.Join(drop, "Mr. Big - To Be With You"), page, filepath.Join(drop, "gone"),
	}, "")
	if len(ids) != 3 {
		t.Fatalf("ids %v", ids)
	}
	for _, id := range ids {
		f.end(id)
	}
	if end := f.end(ids[2]); end.Error != "Dropped file looks like a web page, not a song." || end.Song.Title != "page" || end.Song.Artist != "Unknown artist" {
		t.Errorf("page: %+v", end)
	}
	want := []string{"Band - Song/notes.chart", "Band - Song/video.mp4", "Mr. Big - To Be With You/notes.chart"}
	if got := tree(t, f.songs); !slices.Equal(got, want) {
		t.Errorf("installed %q", got)
	}
	// The dropped originals stay.
	if got := tree(t, drop); len(got) != 3 {
		t.Errorf("dropped files now %q", got)
	}

	missing := filepath.Join(drop, "gone")
	id := f.m.EnqueueLocal(missing, model.SongResult{}, "")
	if end := f.end(id); end.Error != "Local file no longer exists: "+missing || *end.Song.Source != "Local file" {
		t.Errorf("missing: %+v", end)
	}
	f.noLeftovers()
}

func TestSnapshotsAndClearing(t *testing.T) {
	f := newFixture(t, "")
	link := ""
	year := 2000
	song := model.SongResult{DownloadURL: &link, Year: &year, GameFormats: []string{"ch"}}
	id := f.m.Enqueue(song, "", model.EnqueueOptions{})
	end := f.end(id)
	year, song.GameFormats[0], *end.Song.Year, end.Song.GameFormats[0] = 1, "x", 2, "y"
	all := f.m.All()
	*all[0].Song.Year = 3
	if got := f.m.All()[0].Song; *got.Year != 2000 || got.GameFormats[0] != "ch" {
		t.Errorf("shared state: %d %v", *got.Year, got.GameFormats)
	}
	waiting := f.server.URL + "/hold/a"
	running := f.m.Enqueue(model.SongResult{DownloadURL: &waiting}, "", model.EnqueueOptions{})
	f.m.ClearFinished()
	if all := f.m.All(); len(all) != 1 || all[0].ID != running {
		t.Errorf("after clearing: %+v", all)
	}
}

func TestSongWithLinkedAudioInstallsWithIt(t *testing.T) {
	needShell(t)
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	for _, m := range []struct {
		name, content string
		mode          fs.FileMode
	}{
		{"x/notes.chart", "c", 0o644},
		{"x/real.ogg", "AUDIO", 0o644},
		{"x/song.ogg", "real.ogg", fs.ModeSymlink | 0o777},
	} {
		h := &zip.FileHeader{Name: m.name}
		h.SetMode(m.mode)
		file, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		file.Write([]byte(m.content))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, "exit 1")
	id := f.m.Enqueue(f.song("a.zip", data.Bytes()), "", model.EnqueueOptions{})
	if job := f.end(id); job.Stage != model.StageDone {
		t.Fatalf("job ended %s: %s", job.Stage, job.Error)
	}
	f.noLeftovers()
	got, err := os.ReadFile(filepath.Join(f.songs, "Artist - Title", "song.ogg"))
	if err != nil || string(got) != "AUDIO" {
		t.Errorf("audio %q, %v", got, err)
	}
}
