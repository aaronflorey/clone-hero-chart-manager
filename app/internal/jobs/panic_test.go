package jobs_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/auron-labs/mygo/framework/errorreport"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/jobs"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// brokenInstaller panics on the song titled "bad".
type brokenInstaller struct{ jobs.Installer }

func (brokenInstaller) Install(_ string, song model.SongResult, _ string) ([]string, error) {
	if song.Title == "bad" {
		panic("broken installer")
	}
	return []string{"installed"}, nil
}

func TestPanicFailsOnlyItsJob(t *testing.T) {
	var mu sync.Mutex
	var reported bytes.Buffer
	collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = io.Copy(&reported, r.Body)
	}))
	defer collector.Close()
	t.Setenv("SENTRY_DSN", strings.Replace(collector.URL, "://", "://key@", 1)+"/1")
	if err := errorreport.Init("test"); err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)

	ends := make(chan model.DownloadJob, 2)
	m := jobs.New(context.Background(), jobs.Options{
		Config:  config.New(t.TempDir(), nil),
		Library: brokenInstaller{},
		OnUpdate: func(j model.DownloadJob) {
			if j.Stage == model.StageDone || j.Stage == model.StageError {
				ends <- j
			}
		},
	})
	defer m.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.chart"), []byte("c"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad := m.EnqueueLocal(dir, model.SongResult{Title: "bad"}, "")
	m.EnqueueLocal(dir, model.SongResult{Title: "good"}, "")
	for range 2 {
		end := <-ends
		if end.ID == bad {
			if end.Stage != model.StageError || !strings.Contains(end.Error, "broken installer") {
				t.Errorf("panicking job: %+v", end)
			}
		} else if end.Stage != model.StageDone {
			t.Errorf("other job: %+v", end)
		}
	}
	errorreport.Flush()
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(reported.String(), "broken installer") {
		t.Error("the panic was not reported")
	}
	// A job removes its folder after reporting its end.
	m.Close()
	if left, err := os.ReadDir(temp); err != nil || len(left) != 0 {
		t.Errorf("left in the temp folder: %v %v", left, err)
	}
}
