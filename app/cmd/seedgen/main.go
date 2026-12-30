// Command seedgen builds the catalog snapshot that is bundled with the app, so
// that a new install need not download the whole catalog. Run it from the app
// directory.
package main

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/catalog"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sources"
)

const (
	out = "build/catalog-seed.db.gz"
	// maxAge is how old a snapshot is still bundled; the app fetches what is
	// newer by itself.
	maxAge = 7 * 24 * time.Hour
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("catalog seed failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	if info, err := os.Stat(out); err == nil && time.Since(info.ModTime()) < maxAge {
		slog.Info("catalog seed is fresh, skipping", "path", out, "bytes", info.Size())
		return nil
	}
	work, err := os.MkdirTemp("", "chm-seed-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	db := filepath.Join(work, "catalog-seed.db")
	if err := build(ctx, db); err != nil {
		return err
	}
	// The app builds the indexes itself, so they need not be shipped.
	if err := catalog.Compact(ctx, db); err != nil {
		return err
	}
	if err := compress(db, out); err != nil {
		return fmt.Errorf("compress: %w", err)
	}
	info, err := os.Stat(out)
	if err != nil {
		return err
	}
	slog.Info("catalog seed written", "path", out, "bytes", info.Size())
	return nil
}

// build syncs both databases into a new catalog at path.
func build(ctx context.Context, path string) (err error) {
	cat := catalog.New(path)
	if err := cat.Open(ctx, ""); err != nil {
		return err
	}
	// Closing checkpoints the log, which leaves a single file to compress.
	defer func() { err = errors.Join(err, cat.Close()) }()

	enchor, rv := sources.NewEnchor("", ""), sources.NewRhythmVerse("")
	syncer := catalog.NewSyncer(ctx, cat,
		catalog.PageSource{Fetch: enchor.CatalogPage, PerPage: sources.EnchorCatalogPerPage},
		catalog.PageSource{Fetch: rv.CatalogPage, PerPage: sources.RVCatalogRecords},
		nil)
	defer syncer.Stop()

	start := time.Now()
	slog.Info("full sync starting")
	done := make(chan struct{})
	go func() {
		defer close(done)
		syncer.Sync()
	}()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for running := true; running; {
		select {
		case <-done:
			running = false
		case <-ticker.C:
			st := syncer.Status()
			slog.Info("syncing", "percent", int(st.Progress*100), "rv", st.Counts.RV, "en", st.Counts.EN)
		}
	}
	st := syncer.Status()
	if !st.Usable {
		return fmt.Errorf("seed sync did not complete (rv=%t en=%t)", st.Sources.RV.Ready, st.Sources.EN.Ready)
	}
	slog.Info("full sync done", "took", time.Since(start).Round(time.Second), "rv", st.Counts.RV, "en", st.Counts.EN)
	return nil
}

// compress gzips src into dst, which only appears once complete, so that a
// failed run does not pass for a fresh snapshot.
func compress(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), "catalog-seed-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	zw, err := gzip.NewWriterLevel(tmp, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := io.Copy(zw, in); err != nil {
		return err
	}
	if err := errors.Join(zw.Close(), tmp.Chmod(0o644), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}
