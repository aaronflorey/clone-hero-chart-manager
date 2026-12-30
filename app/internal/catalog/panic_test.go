package catalog_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/auron-labs/mygo/framework/errorreport"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/catalog"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// A panic on a sync goroutine ends the process, so it has to be sent first. The
// sync runs in a process of its own.
func TestPanicDuringSyncIsReported(t *testing.T) {
	if dir := os.Getenv("PANIC_SYNC_DIR"); dir != "" {
		if err := errorreport.Init("test"); err != nil {
			t.Fatal(err)
		}
		c := catalog.New(filepath.Join(dir, "catalog.db"))
		if err := c.Open(t.Context(), ""); err != nil {
			t.Fatal(err)
		}
		broken := catalog.PageSource{PerPage: 1, Fetch: func(context.Context, int) (model.CatalogPage, error) {
			panic("broken page")
		}}
		catalog.NewSyncer(t.Context(), c, broken, broken, nil).Sync()
		return
	}

	var reported atomic.Bool
	collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err == nil && strings.Contains(string(body), "broken page") {
			reported.Store(true)
		}
	}))
	defer collector.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^TestPanicDuringSyncIsReported$")
	cmd.Env = append(os.Environ(), "PANIC_SYNC_DIR="+t.TempDir(),
		"SENTRY_DSN=http://key@"+collector.Listener.Addr().String()+"/1")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("the panic did not end the process:\n%s", out)
	}
	if !reported.Load() {
		t.Error("the panic was not reported")
	}
}
