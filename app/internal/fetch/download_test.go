package fetch_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/fetch"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// hosting answers requests for any host with handler. The handler finds the
// original host in r.Host.
func hosting(t *testing.T, handler http.HandlerFunc) *fetch.Downloader {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	target, _ := url.Parse(server.URL)
	return fetch.NewDownloader(roundTrip(func(r *http.Request) (*http.Response, error) {
		out := r.Clone(r.Context())
		out.Host, out.URL.Scheme, out.URL.Host = r.URL.Host, target.Scheme, target.Host
		res, err := http.DefaultTransport.RoundTrip(out)
		if res != nil {
			res.Request = r
		}
		return res, err
	}))
}

func TestResolve(t *testing.T) {
	downloader := hosting(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Host + r.URL.Path {
		case "bit.ly/x":
			http.Redirect(w, r, "https://drive.google.com/open?id=SHORT", http.StatusFound)
		case "www.mediafire.com/file/a":
			io.WriteString(w, `<a href="/other">x</a><a href="//download12.mediafire.com/a?k=1&amp;j=2">get</a>`)
		case "www.mediafire.com/file/script":
			io.WriteString(w, `<script>var u = 'http://download1.mediafire.com/s';</script>`)
		}
	})
	for link, want := range map[string]string{
		"https://drive.google.com/file/d/ABC/view": "https://drive.usercontent.google.com/download?id=ABC&export=download&confirm=t",
		"https://bit.ly/x":                         "https://drive.usercontent.google.com/download?id=SHORT&export=download&confirm=t",
		"https://www.mediafire.com/file/a":         "https://download12.mediafire.com/a?k=1&j=2",
		"https://www.mediafire.com/file/script":    "http://download1.mediafire.com/s",
		"https://www.dropbox.com/s/a.zip?dl=0":     "https://www.dropbox.com/s/a.zip?dl=1",
		"https://rhythmverse.co/download_file/a/b": "https://rhythmverse.co/download_file/a/b",
	} {
		if got, err := downloader.Resolve(context.Background(), link); err != nil || got != want {
			t.Errorf("Resolve(%s) = %q, %v; want %q", link, got, err, want)
		}
	}
	if _, err := downloader.Resolve(context.Background(), "https://mega.nz/file/a"); err == nil || !strings.HasPrefix(err.Error(), "Hosted on MEGA") {
		t.Errorf("MEGA: %v", err)
	}
}

func TestDownloadDriveWarningPage(t *testing.T) {
	downloader := hosting(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("uuid") == "" {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<form action="https://drive.usercontent.google.com/go"><input type="hidden" name="id" value="ABC"><input type="hidden" name="uuid" value="u-1"></form>`)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename*=UTF-8''My%20Song.zip`)
		io.WriteString(w, "payload "+r.URL.Path+" "+r.URL.RawQuery)
	})
	dest := filepath.Join(t.TempDir(), "f")
	name, err := downloader.DownloadTo(context.Background(), "https://drive.google.com/file/d/ABC/view", dest, nil)
	if err != nil || name != "My Song.zip" {
		t.Fatalf("name %q, error %v", name, err)
	}
	if got := tree(t, filepath.Dir(dest))["f"]; got != "payload /go id=ABC&uuid=u-1" {
		t.Errorf("saved %q", got)
	}
}

func TestDownloadShortBody(t *testing.T) {
	for _, test := range []struct {
		name       string
		shortTimes int
		wantError  string
	}{
		{"recovers on the second attempt", 1, ""},
		{"gives up after two", 2, "Download was truncated (got 4 of 10 bytes). The host closed the connection early. Try again, or open the page in your browser."},
	} {
		t.Run(test.name, func(t *testing.T) {
			requests := 0
			downloader := hosting(t, func(w http.ResponseWriter, _ *http.Request) {
				requests++
				w.Header().Set("Content-Length", "10")
				if requests <= test.shortTimes {
					io.WriteString(w, "0123")
					return
				}
				io.WriteString(w, "0123456789")
			})
			_, err := downloader.DownloadTo(context.Background(), "https://host.test/a.zip", filepath.Join(t.TempDir(), "f"), nil)
			if got := fmt.Sprint(err); err == nil && test.wantError != "" || err != nil && got != test.wantError {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestDownloadFailures(t *testing.T) {
	downloader := hosting(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		panic(http.ErrAbortHandler)
	})
	dest := filepath.Join(t.TempDir(), "f")
	_, err := downloader.DownloadTo(context.Background(), "https://host.test/gone", dest, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "The file is no longer on the host (HTTP 404).") {
		t.Errorf("404: %v", err)
	}
	if _, err := downloader.DownloadTo(context.Background(), "https://host.test/drop", dest, nil); !errors.Is(err, fetch.ErrUnreachable) {
		t.Errorf("dropped connection: %v", err)
	}
}

func TestDownloadCanceledMidway(t *testing.T) {
	downloader := hosting(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "start")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := downloader.DownloadTo(ctx, "https://host.test/a", filepath.Join(t.TempDir(), "f"), func(fetch.Progress) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestDownloadDriveFolder(t *testing.T) {
	pages := map[string]string{
		// The label before a row's data-id belongs to the previous row.
		"/drive/folders/root": `<div data-id="_gd"></div>
			<div data-id="f1"><div data-id="f1" aria-label="notes.chart Unknown File"></div></div>
			<div data-id="d1"><span aria-label="Extras Folder"></span></div>
			<div data-id="d2"><span aria-label=".. Folder"></span></div>`,
		"/drive/folders/d1": `<div data-id="f2" aria-label="a: b.ini Text"></div>`,
		"/drive/folders/d2": `<div data-id="f3" aria-label="song.ogg Audio"></div>`,
	}
	downloader := hosting(t, func(w http.ResponseWriter, r *http.Request) {
		if id := r.URL.Query().Get("id"); id != "" {
			io.WriteString(w, id)
			return
		}
		io.WriteString(w, pages[r.URL.Path])
	})
	parent := t.TempDir()
	err := downloader.DownloadDriveFolder(context.Background(), "https://drive.google.com/drive/folders/root", filepath.Join(parent, "out"), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"out/notes.chart": "f1", "out/Extras/a_ b.ini": "f2", "out/file/song.ogg": "f3"}
	if got := tree(t, parent); !maps.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestGuessFileName(t *testing.T) {
	for link, want := range map[string]string{
		"https://h.test/a/My%20Song.zip?x=1": "My Song.zip",
		"https://h.test/":                    "download",
		"https://h.test/bad%ff":              "download",
		"https://h.test/..%2F..%2Fevil":      ".._.._evil",
		"https://h.test/%2e%2e":              "download",
		"not a url":                          "download",
	} {
		if got := fetch.GuessFileName(link); got != want {
			t.Errorf("GuessFileName(%q) = %q, want %q", link, got, want)
		}
	}
}
