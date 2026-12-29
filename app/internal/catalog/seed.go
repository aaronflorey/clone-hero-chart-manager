package catalog

import (
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Open opens the database, unpacking or replacing it from the gzipped snapshot
// bundled with the app, so that the catalog need not be downloaded. A damaged
// database is recreated; one that is merely out of reach, as on a full disk, is
// left alone and reported. A missing snapshot is no error.
func (c *Catalog) Open(ctx context.Context, seedGzPath string) error {
	c.ensureSeed(seedGzPath)
	c.upgradeFromSeed(ctx, seedGzPath)
	err := c.open(ctx)
	if err == nil || ctx.Err() != nil || environmental(err) {
		return err
	}
	slog.Warn("catalog open failed, recreating", "path", c.path, "error", err)
	if err := removeDB(c.path); err != nil {
		return fmt.Errorf("recreate catalog: %w", err)
	}
	c.ensureSeed(seedGzPath)
	return c.open(ctx)
}

// environmental reports whether a failure comes from the disk or the system and
// not from the content of the database, whose measured loudness cannot be
// downloaded again.
func environmental(err error) bool {
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Code() & 0xff { // the rest is the extended code
	case sqlite3.SQLITE_FULL, sqlite3.SQLITE_IOERR, sqlite3.SQLITE_CANTOPEN,
		sqlite3.SQLITE_NOMEM, sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
		return true
	}
	return false
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// removeDB removes a database and its write-ahead log.
func removeDB(path string) error {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func gunzip(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	zr, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	_, err = io.Copy(out, zr)
	return err
}

// ensureSeed unpacks the snapshot when there is no database yet. Unpacking goes
// through a temporary file, so that an interrupted one leaves no half database.
func (c *Catalog) ensureSeed(seedGzPath string) {
	if exists(c.path) || !exists(seedGzPath) {
		return
	}
	tmp := c.path + ".seed"
	err := gunzip(seedGzPath, tmp)
	if err == nil {
		err = os.Rename(tmp, c.path)
	}
	if err != nil {
		os.Remove(tmp)
		slog.Warn("catalog seed unpack failed, will build from the APIs", "seed", seedGzPath, "error", err)
		return
	}
	slog.Info("catalog seeded from the bundled snapshot")
}

// upgradeFromSeed replaces a database of another data version, or one that was
// in the middle of fetching everything again, with the bundled snapshot, which
// takes seconds instead of the minutes of a full fetch. Measured loudness is
// kept.
func (c *Catalog) upgradeFromSeed(ctx context.Context, seedGzPath string) {
	if !exists(c.path) || !exists(seedGzPath) {
		return
	}
	current, outdated, err := inspect(ctx, c.path)
	if err != nil {
		// open reports an unreadable database and replaces it.
		slog.Warn("catalog inspection failed", "path", c.path, "error", err)
		return
	}
	if !outdated {
		return
	}
	tmp := c.path + ".seed"
	replaced, err := c.replaceWithSeed(ctx, seedGzPath, tmp)
	if err != nil {
		slog.Warn("catalog snapshot upgrade failed, will backfill from the APIs", "seed", seedGzPath, "error", err)
	} else if replaced {
		slog.Info("catalog replaced with the bundled snapshot", "from", current, "to", DataVersion)
	}
	if err := removeDB(tmp); err != nil {
		slog.Warn("catalog snapshot cleanup failed", "path", tmp, "error", err)
	}
}

// inspect returns the data version of a database, "" when it has none, and
// whether a snapshot should replace it.
func inspect(ctx context.Context, path string) (version string, outdated bool, err error) {
	db, err := openDB(ctx, path, "ro", 1)
	if err != nil {
		return "", false, err
	}
	defer db.Close()
	version = dataVersion(ctx, db)
	// A source with its cursor reset is fetching everything again. A file
	// without meta has nothing running, so a failed probe means the same.
	var pending int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM meta d JOIN meta c ON c.key = 'cursor:' || substr(d.key, 11)
WHERE d.key IN ('full_done:rv', 'full_done:en') AND d.value = '1' AND c.value = '0'`).Scan(&pending); err != nil {
		slog.Warn("catalog has no readable settings", "path", path, "error", err)
	}
	return version, version != DataVersion || pending > 0, nil
}

// dataVersion returns "" when the version cannot be read, as of a database
// older than versions or a damaged one; both are to be replaced.
func dataVersion(ctx context.Context, db *sql.DB) string {
	var v string
	if err := db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'data_version'`).Scan(&v); err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.Warn("catalog data version unreadable", "error", err)
	}
	return v
}

// replaceWithSeed reports false, without error, for a snapshot of an older data
// version.
func (c *Catalog) replaceWithSeed(ctx context.Context, seedGzPath, tmp string) (bool, error) {
	// A log left by an interrupted run must not apply to the new file.
	if err := removeDB(tmp); err != nil {
		return false, err
	}
	if err := gunzip(seedGzPath, tmp); err != nil {
		return false, fmt.Errorf("unpack: %w", err)
	}
	seed, err := openDB(ctx, tmp, "rw", 1)
	if err != nil {
		return false, fmt.Errorf("open snapshot: %w", err)
	}
	defer seed.Close()
	if dataVersion(ctx, seed) != DataVersion {
		return false, nil
	}
	if _, err := seed.ExecContext(ctx, `ATTACH DATABASE ? AS old`, c.path); err != nil {
		return false, fmt.Errorf("attach the old catalog: %w", err)
	}
	// Older catalogs have no loudness table.
	var measured bool
	if err := seed.QueryRowContext(ctx, `SELECT COUNT(*) FROM old.sqlite_master WHERE type = 'table' AND name = 'loudness'`).Scan(&measured); err != nil {
		return false, fmt.Errorf("read the old catalog: %w", err)
	}
	if measured {
		if _, err := seed.ExecContext(ctx, `INSERT OR REPLACE INTO loudness (rel, lufs, peak, sig) SELECT rel, lufs, peak, sig FROM old.loudness`); err != nil {
			return false, fmt.Errorf("carry over loudness: %w", err)
		}
	}
	if _, err := seed.ExecContext(ctx, `DETACH DATABASE old`); err != nil {
		return false, fmt.Errorf("detach the old catalog: %w", err)
	}
	if err := seed.Close(); err != nil {
		return false, fmt.Errorf("close snapshot: %w", err)
	}
	if err := removeDB(c.path); err != nil {
		return false, fmt.Errorf("remove the old catalog: %w", err)
	}
	if err := os.Rename(tmp, c.path); err != nil {
		return false, fmt.Errorf("install snapshot: %w", err)
	}
	return true, nil
}
