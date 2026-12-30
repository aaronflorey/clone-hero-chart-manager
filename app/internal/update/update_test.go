package update_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/update"
)

type redirect struct{ to *url.URL }

func (r redirect) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = r.to.Scheme, r.to.Host
	return http.DefaultTransport.RoundTrip(req)
}

// github serves handler in place of the GitHub API.
func github(t *testing.T, handler http.HandlerFunc) *http.Client {
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: redirect{address}}
}

func latest(tag string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"tag_name":"` + tag + `","html_url":"https://example.test/` + tag + `"}`))
	}
}

func TestIsNewer(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"1.10.0", "1.9.9", true},
		{"v1.7.1", "1.7.1", false},
		{"1.7", "1.7.0", false},
		{"1.7.0.1", "1.7.0", true},
		{"1.7.0-beta.2", "1.7.0", true}, // every number counts
		{"1.7.0-rc", "1.7.0", false},
		{"1.6.9", "1.7.0", false},
	} {
		if got := update.IsNewer(c.latest, c.current); got != c.want {
			t.Errorf("IsNewer(%q, %q) = %v", c.latest, c.current, got)
		}
	}
}

func TestNoteLists(t *testing.T) {
	client := github(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`[
			{"tag_name":"v1.6.2"},
			{"tag_name":"v1.8.0","name":"Future"},
			{"tag_name":"v1.7.9","draft":true},
			{"tag_name":"v1.7.0","body":null},
			{"tag_name":"v1.7.2","prerelease":true},
			{"tag_name":"v1.7.1"},
			{"tag_name":""}
		]`))
	})
	releases := update.NewReleases("1.7.1", t.TempDir(), client)
	versions := func(notes []model.ReleaseNotes) []string {
		var v []string
		for _, n := range notes {
			v = append(v, n.Version)
		}
		return v
	}
	ctx := context.Background()
	for name, c := range map[string]struct{ got, want []string }{
		"all":       {versions(releases.NotesSince(ctx, "", 8)), []string{"1.8.0", "1.7.1", "1.7.0", "1.6.2"}},
		"since":     {versions(releases.NotesSince(ctx, "v1.7.0", 8)), []string{"1.8.0", "1.7.1"}},
		"limited":   {versions(releases.NotesSince(ctx, "1.0.0", 1)), []string{"1.8.0"}},
		"milestone": {versions(releases.NotesMilestone(ctx)), []string{"1.7.1", "1.7.0"}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s = %v, want %v", name, c.got, c.want)
		}
	}
}

func TestCurrentNotesAreCachedPerVersion(t *testing.T) {
	var requests atomic.Int32
	var body atomic.Value
	body.Store("")
	client := github(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		if body.Load() == "offline" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Write([]byte(`{"body":"` + body.Load().(string) + `"}`))
	})
	dir := t.TempDir()
	cache := filepath.Join(dir, "release-notes.json")
	ctx := context.Background()
	notes := func(version string) *model.ReleaseNotes {
		return update.NewReleases(version, dir, client).CurrentNotes(ctx)
	}

	body.Store("offline")
	releases := update.NewReleases("1.0.0", dir, client)
	if got := releases.CurrentNotes(ctx); got != nil {
		t.Fatalf("offline: %+v", got)
	}
	body.Store("")
	if got := releases.CurrentNotes(ctx); got == nil {
		t.Fatal("a failure was remembered")
	}
	if _, err := os.Stat(cache); err == nil {
		t.Fatal("notes without a body were cached")
	}

	body.Store("first")
	notes("1.0.0")
	before := requests.Load()
	if got := notes("1.0.0"); got == nil || got.Body != "first" || requests.Load() != before {
		t.Fatalf("cached notes = %+v, %d new requests", got, requests.Load()-before)
	}
	body.Store("second")
	if got := notes("1.1.0"); got == nil || got.Body != "second" || got.Version != "1.1.0" {
		t.Fatalf("notes of the next version = %+v", got)
	}
}

type fakeUpdater struct {
	enabled   bool
	found     *update.Available
	err       error
	restarted int
}

func (f *fakeUpdater) Enabled() bool { return f.enabled }
func (f *fakeUpdater) Check(context.Context) (*update.Available, error) {
	return f.found, f.err
}
func (f *fakeUpdater) Restart() { f.restarted++ }

type recorder chan any

func (r recorder) events() update.Events {
	return update.Events{
		Available:  func(e model.UpdateAvailable) { r <- e },
		Progress:   func(e model.UpdateProgress) { r <- e },
		Downloaded: func(e model.UpdateDownloaded) { r <- e },
	}
}

func (r recorder) drain() (events []any) {
	for {
		select {
		case e := <-r:
			events = append(events, e)
		default:
			return events
		}
	}
}

func service(t *testing.T, updater *fakeUpdater, goos string, handler http.HandlerFunc) (*update.Service, recorder) {
	events := make(recorder, 16)
	releases := update.NewReleases("1.0.0", t.TempDir(), github(t, handler))
	return update.NewService(releases, updater, goos, events.events()), events
}

func TestCheckDownloadAndRestart(t *testing.T) {
	updater := &fakeUpdater{enabled: true, found: &update.Available{
		Version: "2.0.0",
		Install: func(_ context.Context, progress func(int64, int64)) error {
			progress(1, 0) // size unknown
			progress(1, 3)
			progress(1, 3)
			progress(3, 3)
			return nil
		},
	}}
	s, events := service(t, updater, "windows", latest("v9.9.9"))
	ctx := context.Background()

	if got := s.Download(ctx); got.OK {
		t.Fatal("downloaded before any check")
	}
	got := s.CheckNow(ctx)
	if got.Status != model.UpdateStatusAvailable || got.Version != "2.0.0" || !*got.CanAutoUpdate {
		t.Fatalf("check = %+v", got)
	}
	s.Restart()
	if updater.restarted != 0 {
		t.Fatal("restarted with nothing installed")
	}
	if got := s.Download(ctx); !got.OK {
		t.Fatalf("download = %+v", got)
	}
	s.Restart()
	want := []any{
		model.UpdateAvailable{Version: "2.0.0", CanAutoUpdate: true},
		model.UpdateProgress{Percent: 33},
		model.UpdateProgress{Percent: 100},
		model.UpdateDownloaded{Version: "2.0.0"},
	}
	if got := events.drain(); !slices.Equal(got, want) || updater.restarted != 1 {
		t.Fatalf("events = %+v, restarts = %d", got, updater.restarted)
	}
}

func TestFailedDownloadOffersTheReleasePage(t *testing.T) {
	updater := &fakeUpdater{enabled: true, found: &update.Available{
		Version: "2.0.0",
		Install: func(context.Context, func(int64, int64)) error { return errors.New("bad signature") },
	}}
	s, events := service(t, updater, "linux", latest("v2.0.0"))
	ctx := context.Background()
	s.CheckNow(ctx)
	events.drain()

	for range 2 {
		if got := s.Download(ctx); got.OK || got.Error != "bad signature" {
			t.Fatalf("download = %+v", got)
		}
	}
	want := []any{model.UpdateAvailable{Version: "2.0.0", URL: "https://example.test/v2.0.0"}}
	if got := events.drain(); !slices.Equal(got, want) {
		t.Fatalf("events = %+v", got)
	}
	s.Restart()
	if updater.restarted != 0 {
		t.Fatal("restarted after a failed install")
	}
}

// Installing again would replace the version kept for rolling back with the new one.
func TestInstalledVersionIsNotInstalledAgain(t *testing.T) {
	var installs atomic.Int32
	updater := &fakeUpdater{enabled: true, found: &update.Available{
		Version: "2.0.0",
		Install: func(context.Context, func(int64, int64)) error { installs.Add(1); return nil },
	}}
	s, events := service(t, updater, "windows", latest("v2.0.0"))
	ctx := context.Background()
	s.CheckNow(ctx)
	s.Download(ctx)
	s.CheckNow(ctx)
	events.drain()
	if got := s.Download(ctx); !got.OK || installs.Load() != 1 {
		t.Fatalf("download = %+v, %d installs", got, installs.Load())
	}
	want := []any{model.UpdateDownloaded{Version: "2.0.0"}}
	if got := events.drain(); !slices.Equal(got, want) {
		t.Fatalf("events = %+v", got)
	}
}

// Without an updater that works, the latest release is offered as a link.
func TestManualUpdates(t *testing.T) {
	newer := &update.Available{Version: "5.0.0"}
	for name, c := range map[string]struct {
		updater *fakeUpdater
		goos    string
	}{
		"macOS":             {&fakeUpdater{enabled: true, found: newer}, "darwin"},
		"package manager":   {&fakeUpdater{found: newer}, "linux"},
		"updater has error": {&fakeUpdater{enabled: true, err: errors.New("no manifest")}, "windows"},
	} {
		t.Run(name, func(t *testing.T) {
			s, events := service(t, c.updater, c.goos, latest("v2.0.0"))
			got := s.CheckNow(context.Background())
			if got.Status != model.UpdateStatusAvailable || got.Version != "2.0.0" || *got.CanAutoUpdate || got.URL != "https://example.test/v2.0.0" {
				t.Fatalf("check = %+v", got)
			}
			events.drain()

			s.CheckAfter(0, func() bool { return true })
			select {
			case e := <-events:
				if e != (model.UpdateAvailable{Version: "2.0.0", URL: "https://example.test/v2.0.0"}) {
					t.Fatalf("at launch: %+v", e)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("nothing offered at launch")
			}
		})
	}
}

func TestCheckNowWithoutANewerVersion(t *testing.T) {
	s, events := service(t, &fakeUpdater{enabled: true}, "windows", latest("v9.0.0"))
	if got := s.CheckNow(context.Background()); got.Status != model.UpdateStatusUpToDate || got.Version != "1.0.0" {
		t.Errorf("updater up to date: %+v", got)
	}
	if got := events.drain(); len(got) != 0 {
		t.Errorf("updater events = %+v", got)
	}
	s, events = service(t, &fakeUpdater{}, "linux", latest("v1.0.0"))
	if got := s.CheckNow(context.Background()); got.Status != model.UpdateStatusUpToDate || got.Version != "1.0.0" {
		t.Errorf("release up to date: %+v", got)
	}
	s, _ = service(t, &fakeUpdater{}, "linux", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	if got := s.CheckNow(context.Background()); got.Status != model.UpdateStatusError {
		t.Errorf("rate limited: %+v", got)
	}
	if got := events.drain(); len(got) != 0 {
		t.Errorf("events = %+v", got)
	}
}

func TestLaunchCheckCanBeTurnedOff(t *testing.T) {
	s, events := service(t, &fakeUpdater{}, "linux", latest("v2.0.0"))
	asked := make(chan struct{})
	s.CheckAfter(0, func() bool { close(asked); return false })
	<-asked
	select {
	case e := <-events:
		t.Fatalf("offered %+v", e)
	case <-time.After(200 * time.Millisecond):
	}
}
