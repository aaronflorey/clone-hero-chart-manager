// Package catalog keeps the metadata of every chart of both databases in a local
// SQLite file, which answers filters the live APIs cannot, over the whole
// catalog. The file also caches measured song loudness.
package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	jsonv2 "encoding/json/v2"

	// Scans of the whole catalog are markedly faster with this SQLite than with
	// the WebAssembly based one.
	_ "modernc.org/sqlite"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// ErrNotOpen is returned while the database is not open.
var ErrNotOpen = errors.New("Catalog DB is not initialized")

// Source is the database a catalog row comes from, as stored in the file.
type Source string

// The row sources.
const (
	SourceRV Source = "rv"
	SourceEN Source = "en"
)

// Catalog is the catalog database. It is safe for concurrent use.
type Catalog struct {
	path string

	mu sync.RWMutex
	// write is a single connection; read is a read-only pool, so that queries
	// run next to the writes of a sync. Both are nil while the database is closed.
	write, read *sql.DB
	// indexed is false if the last open could not build the indexes.
	indexed bool

	// cacheMu guards the owned keys and the cached counts.
	cacheMu sync.Mutex
	// owned is the JSON array of the owned song keys.
	owned  string
	counts map[string]int
	// generation changes whenever cached counts stop being valid, so that a
	// count which was running meanwhile is not cached.
	generation int
}

// New returns the catalog stored at path. It is unusable until Open succeeds.
func New(path string) *Catalog {
	return &Catalog{path: path, owned: "[]", counts: map[string]int{}}
}

const schema = `
CREATE TABLE IF NOT EXISTS charts (
  src TEXT NOT NULL,
  uid TEXT NOT NULL,
  key TEXT NOT NULL,
  file_id INTEGER,
  song_id INTEGER,
  title TEXT NOT NULL COLLATE NOCASE,
  artist TEXT NOT NULL COLLATE NOCASE,
  album TEXT NOT NULL COLLATE NOCASE,
  genre TEXT NOT NULL COLLATE NOCASE,
  year INTEGER,
  length_s INTEGER,
  art TEXT,
  d_guitar INTEGER, d_bass INTEGER, d_drums INTEGER, d_vocals INTEGER,
  d_keys INTEGER, d_proguitar INTEGER, d_probass INTEGER, d_prokeys INTEGER,
  d_guitarghl INTEGER, d_bassghl INTEGER, d_band INTEGER,
  expert_only INTEGER,
  levels TEXT,
  charter TEXT,
  charter_plain TEXT COLLATE NOCASE,
  merge_key TEXT NOT NULL DEFAULT '',
  norm_key TEXT NOT NULL DEFAULT '',
  host TEXT,
  gameformat TEXT,
  gameformats TEXT NOT NULL DEFAULT '[]',
  needs_conversion INTEGER NOT NULL DEFAULT 0,
  official INTEGER NOT NULL DEFAULT 0,
  download_url TEXT,
  download_page_url TEXT,
  external_url TEXT,
  drive_folder_url TEXT,
  size_bytes INTEGER,
  downloads INTEGER,
  modified INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (src, uid)
);
CREATE TABLE IF NOT EXISTS meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS loudness (
  rel TEXT PRIMARY KEY,
  lufs REAL NOT NULL,
  peak REAL NOT NULL,
  sig TEXT NOT NULL
);
`

// indexes only speed up queries. They are built apart from the schema, as
// some of their columns only exist after a migration, and as building them
// takes space that a full disk does not have.
//
// The dedupe index holds all the duplicate probe of a query of both databases
// reads, so that the probe never touches the table. modified serves the
// newest-first order across the databases and norm_key "Hide owned". A page
// sorted by length or downloads comes out of an index of exactly that order,
// one per direction. The genre index saves Genres from sorting the whole
// catalog.
var indexes = []struct{ name, on string }{
	{"idx_charts_artist", "charts(artist)"},
	{"idx_charts_title", "charts(title)"},
	{"idx_charts_modified", "charts(src, modified DESC)"},
	{"idx_charts_format", "charts(src, gameformat)"},
	{"idx_charts_dedupe", "charts(merge_key, src, modified)"},
	{"idx_charts_modified_all", "charts(modified)"},
	{"idx_charts_normkey", "charts(norm_key)"},
	{"idx_charts_downloads_desc", "charts(downloads IS NULL, downloads DESC, artist)"},
	{"idx_charts_downloads_asc", "charts(downloads IS NULL, downloads, artist)"},
	{"idx_charts_length_desc", "charts(length_s IS NULL, length_s DESC, artist)"},
	{"idx_charts_length_asc", "charts(length_s IS NULL, length_s, artist)"},
	{"idx_charts_genre", "charts(lower(trim(genre)), trim(genre))"},
}

// openDB opens a database file in a mode of SQLite's URIs, with at most conns
// connections.
func openDB(ctx context.Context, path, mode string, conns int) (*sql.DB, error) {
	p := (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
	// A UNC path needs an empty authority, or its server is taken for one.
	if strings.HasPrefix(p, "//") {
		p = "//" + p
	}
	// Counts scan the whole catalog, so readers keep more of it in memory. The
	// file is not mapped: an I/O error on a mapped page crashes the app.
	cacheKiB := "16000"
	if mode == "ro" {
		cacheKiB = "65536"
	}
	db, err := sql.Open("sqlite", "file:"+p+"?mode="+mode+
		"&_pragma=busy_timeout(5000)&_pragma=cache_size(-"+cacheKiB+")&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(conns)
	db.SetMaxIdleConns(conns)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// readers is how many queries run at once, so that a quick one need not wait
// for a slow one. Each connection has its own cache.
const readers = 2

// open opens or creates the database and brings its schema up to date.
func (c *Catalog) open(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.write != nil {
		return nil
	}
	write, err := openDB(ctx, c.path, "rwc", 1)
	if err != nil {
		return fmt.Errorf("open catalog: %w", err)
	}
	// WAL lets queries run while a sync writes.
	_, err = write.ExecContext(ctx, `PRAGMA journal_mode = WAL;`+schema)
	if err == nil {
		err = migrate(ctx, write)
	}
	indexed := false
	if err == nil {
		if indexErr := buildIndexes(ctx, write); indexErr == nil {
			indexed = true
		} else if err = ctx.Err(); err == nil {
			slog.Warn("catalog indexes not built, queries will be slow", "path", c.path, "error", indexErr)
		}
	}
	if err != nil {
		write.Close()
		return fmt.Errorf("prepare catalog: %w", err)
	}
	read, err := openDB(ctx, c.path, "ro", readers)
	if err != nil {
		write.Close()
		return fmt.Errorf("open catalog reader: %w", err)
	}
	c.write, c.read, c.indexed = write, read, indexed
	c.invalidate()
	return nil
}

// Close checkpoints the write-ahead log, which leaves a single file, and closes
// the database.
func (c *Catalog) Close() error {
	c.mu.Lock()
	write, read := c.write, c.read
	c.write, c.read = nil, nil
	c.mu.Unlock()
	if write == nil {
		return nil
	}
	readErr := read.Close()
	if _, err := write.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		slog.Warn("catalog checkpoint failed", "path", c.path, "error", err)
	}
	return errors.Join(readErr, write.Close())
}

func (c *Catalog) writer() (*sql.DB, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.write == nil {
		return nil, ErrNotOpen
	}
	return c.write, nil
}

func (c *Catalog) reader() (*sql.DB, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.read == nil {
		return nil, ErrNotOpen
	}
	return c.read, nil
}

// Merge key versions: 1 was artist|title|charter, 2 added the difficulties.
// Norm key version 3 gave 2x Bass Pedal versions their own key. All keys are
// recomputed when a version changes.
const (
	mergeKeyVersion = "2"
	normKeyVersion  = "3"
)

// migrate adds the columns an older file lacks and computes its missing or
// outdated keys.
func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, col := range []struct{ name, decl string }{
		{"merge_key", "TEXT NOT NULL DEFAULT ''"},
		{"norm_key", "TEXT NOT NULL DEFAULT ''"},
		// Old rows keep NULL until a sync fetches them again.
		{"levels", "TEXT"},
	} {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('charts') WHERE name = ?`, col.name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.ExecContext(ctx, `ALTER TABLE charts ADD COLUMN `+col.name+` `+col.decl); err != nil {
				return err
			}
		}
	}
	if err := computeKeys(ctx, tx); err != nil {
		return fmt.Errorf("compute keys: %w", err)
	}
	// Stored even for an empty database, so that a bundled snapshot carries them.
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO meta (key, value) VALUES ('merge_key_version', ?), ('norm_key_version', ?)`,
		mergeKeyVersion, normKeyVersion); err != nil {
		return err
	}
	return tx.Commit()
}

// buildIndexes creates the indexes a file lacks, all of them or none.
func buildIndexes(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, index := range indexes {
		if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS `+index.name+` ON `+index.on); err != nil {
			return fmt.Errorf("build %s: %w", index.name, err)
		}
	}
	// Superseded by the dedupe index.
	if _, err := tx.ExecContext(ctx, `DROP INDEX IF EXISTS idx_charts_mergekey_src`); err != nil {
		return err
	}
	return tx.Commit()
}

// Compact makes the closed catalog at path small enough to ship, by dropping
// the indexes, which Open builds again, and reclaiming their space.
func Compact(ctx context.Context, path string) (err error) {
	db, err := openDB(ctx, path, "rw", 1)
	if err != nil {
		return fmt.Errorf("compact catalog: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var statements []string
	for _, index := range indexes {
		statements = append(statements, `DROP INDEX IF EXISTS `+index.name)
	}
	// The checkpoint leaves everything in the one file.
	statements = append(statements, `VACUUM`, `PRAGMA wal_checkpoint(TRUNCATE)`)
	for _, s := range statements {
		if _, err := db.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("compact catalog: %w", err)
		}
	}
	return nil
}

func computeKeys(ctx context.Context, tx *sql.Tx) error {
	var current int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM meta WHERE (key = 'merge_key_version' AND value = ?) OR (key = 'norm_key_version' AND value = ?)`,
		mergeKeyVersion, normKeyVersion).Scan(&current); err != nil {
		return err
	}
	where := "1=1"
	if current == 2 {
		where = "merge_key = '' OR norm_key = ''"
	}
	rows, err := tx.QueryContext(ctx, `SELECT rowid, artist, title, charter, expert_only,
  d_guitar, d_bass, d_drums, d_vocals, d_keys, d_proguitar, d_probass,
  d_prokeys, d_guitarghl, d_bassghl, d_band
  FROM charts WHERE `+where)
	if err != nil {
		return err
	}
	defer rows.Close()
	type keys struct {
		rowid       int64
		merge, norm string
	}
	var updates []keys
	for rows.Next() {
		var (
			rowid         int64
			artist, title string
			charter       sql.NullString
			expertOnly    sql.Null[int64]
			tiers         [11]sql.Null[float64]
		)
		dest := []any{&rowid, &artist, &title, &charter, &expertOnly}
		for i := range tiers {
			dest = append(dest, &tiers[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		ints := make([]*int, len(tiers))
		for i, t := range tiers {
			ints[i] = intPtr(t)
		}
		updates = append(updates, keys{
			rowid: rowid,
			merge: songid.MergeKeyRaw(artist, title, charter.String, ints, boolPtr(expertOnly)),
			norm:  songid.SongKey(artist, title),
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(updates) == 0 {
		return nil
	}
	upd, err := tx.PrepareContext(ctx, `UPDATE charts SET merge_key = ?, norm_key = ? WHERE rowid = ?`)
	if err != nil {
		return err
	}
	defer upd.Close()
	for _, u := range updates {
		if _, err := upd.ExecContext(ctx, u.merge, u.norm, u.rowid); err != nil {
			return err
		}
	}
	slog.Info("catalog keys migrated", "rows", len(updates))
	return nil
}

func intPtr(v sql.Null[float64]) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.V)
	return &n
}

func boolPtr(v sql.Null[int64]) *bool {
	if !v.Valid {
		return nil
	}
	b := v.V == 1
	return &b
}

// SetOwned sets the song keys that a query with ExcludeOwned hides.
func (c *Catalog) SetOwned(keys []string) error {
	owned, err := jsonv2.Marshal(keys)
	if err != nil {
		return fmt.Errorf("set owned songs: %w", err)
	}
	c.cacheMu.Lock()
	c.owned = string(owned)
	c.cacheMu.Unlock()
	c.invalidate()
	return nil
}

func (c *Catalog) ownedKeys() string {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	return c.owned
}

func (c *Catalog) isIndexed() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.indexed
}

// invalidate forgets the cached counts.
func (c *Catalog) invalidate() {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	clear(c.counts)
	c.generation++
}

const insertSQL = `INSERT OR REPLACE INTO charts (
  src, uid, key, file_id, song_id, title, artist, album, genre, year,
  length_s, art,
  d_guitar, d_bass, d_drums, d_vocals, d_keys, d_proguitar, d_probass,
  d_prokeys, d_guitarghl, d_bassghl, d_band,
  expert_only, levels, charter, charter_plain, merge_key, norm_key, host, gameformat, gameformats,
  needs_conversion, official, download_url, download_page_url, external_url,
  drive_folder_url, size_bytes, downloads, modified
) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

func rowValues(src Source, it model.CatalogItem) ([]any, error) {
	s := it.Song
	formats, err := jsonv2.Marshal(s.GameFormats)
	if err != nil {
		return nil, err
	}
	var charterPlain *string
	if s.Charter != nil && *s.Charter != "" {
		plain := songid.StripRichTags(*s.Charter)
		charterPlain = &plain
	}
	values := []any{src, it.UID, s.Key, s.FileID, s.SongID, s.Title, s.Artist, s.Album, s.Genre, s.Year, s.LengthSeconds, s.AlbumArtURL}
	for _, tier := range songid.MergeTiers(s.Difficulties) {
		values = append(values, tier)
	}
	return append(values,
		s.ExpertOnly, s.Levels, s.Charter, charterPlain, songid.MergeKey(s), songid.SongKey(s.Artist, s.Title),
		s.Source, s.GameFormat, string(formats), s.NeedsConversion, s.Official,
		s.DownloadURL, s.DownloadPageURL, s.ExternalURL, s.DriveFolderURL, s.SizeBytes, s.Downloads, it.ModifiedMs,
	), nil
}

// Upsert stores the items of one source in a single transaction.
func (c *Catalog) Upsert(ctx context.Context, src Source, items []model.CatalogItem) error {
	if len(items) == 0 {
		return nil
	}
	db, err := c.writer()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store %s charts: %w", src, err)
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, insertSQL)
	if err != nil {
		return fmt.Errorf("store %s charts: %w", src, err)
	}
	defer stmt.Close()
	for _, it := range items {
		values, err := rowValues(src, it)
		if err == nil {
			_, err = stmt.ExecContext(ctx, values...)
		}
		if err != nil {
			return fmt.Errorf("store %s chart %q: %w", src, it.UID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store %s charts: %w", src, err)
	}
	c.invalidate()
	return nil
}

// meta returns a stored value, or "" when it is missing.
func (c *Catalog) meta(ctx context.Context, key string) (string, error) {
	db, err := c.writer()
	if err != nil {
		return "", err
	}
	var v string
	err = db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read catalog setting %s: %w", key, err)
	}
	return v, nil
}

func (c *Catalog) setMeta(ctx context.Context, key, value string) error {
	db, err := c.writer()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO meta (key, value) VALUES (?, ?)`, key, value); err != nil {
		return fmt.Errorf("write catalog setting %s: %w", key, err)
	}
	return nil
}

func (c *Catalog) deleteMeta(ctx context.Context, key string) error {
	db, err := c.writer()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM meta WHERE key = ?`, key); err != nil {
		return fmt.Errorf("delete catalog setting %s: %w", key, err)
	}
	return nil
}

// Loudness returns the cached loudness of a library song and the signature of
// the files it was measured on. found is false when there is none.
func (c *Catalog) Loudness(ctx context.Context, rel string) (l model.Loudness, sig string, found bool, err error) {
	db, err := c.writer()
	if err != nil {
		return l, "", false, err
	}
	err = db.QueryRowContext(ctx, `SELECT lufs, peak, sig FROM loudness WHERE rel = ?`, rel).Scan(&l.LUFS, &l.Peak, &sig)
	if errors.Is(err, sql.ErrNoRows) {
		return l, "", false, nil
	}
	if err != nil {
		return l, "", false, fmt.Errorf("read loudness of %s: %w", rel, err)
	}
	return l, sig, true, nil
}

// SetLoudness caches the loudness of a library song.
func (c *Catalog) SetLoudness(ctx context.Context, rel string, l model.Loudness, sig string) error {
	db, err := c.writer()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO loudness (rel, lufs, peak, sig) VALUES (?, ?, ?, ?)`, rel, l.LUFS, l.Peak, sig); err != nil {
		return fmt.Errorf("store loudness of %s: %w", rel, err)
	}
	return nil
}

// sourceCounts returns the number of rows of each source.
func (c *Catalog) sourceCounts(ctx context.Context) (model.CatalogCounts, error) {
	var out model.CatalogCounts
	db, err := c.writer()
	if err != nil {
		return out, err
	}
	rows, err := db.QueryContext(ctx, `SELECT src, COUNT(*) FROM charts GROUP BY src`)
	if err != nil {
		return out, fmt.Errorf("count catalog rows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var src Source
		var n int
		if err := rows.Scan(&src, &n); err != nil {
			return out, fmt.Errorf("count catalog rows: %w", err)
		}
		switch src {
		case SourceRV:
			out.RV = n
		case SourceEN:
			out.EN = n
		}
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("count catalog rows: %w", err)
	}
	return out, nil
}

// genreLimit is how many genres the filter suggests.
const genreLimit = 400

// Genres returns the genres of the catalog, most frequent first. Spellings that
// only differ in case or surrounding spaces count as one. It returns nothing
// while the database is not open.
func (c *Catalog) Genres(ctx context.Context) ([]model.GenreCount, error) {
	db, err := c.writer()
	if errors.Is(err, ErrNotOpen) {
		return nil, nil
	}
	// The inner groups come out of the genre index without a sort. MIN(first)
	// makes the label the spelling of the group's oldest row.
	rows, err := db.QueryContext(ctx, `SELECT g, SUM(n) AS total, MIN(first) FROM (
  SELECT lower(trim(genre)) AS k, trim(genre) AS g, COUNT(*) AS n, MIN(rowid) AS first FROM charts
  WHERE trim(genre) <> '' GROUP BY lower(trim(genre)), trim(genre)
) GROUP BY k ORDER BY total DESC LIMIT ?`, genreLimit)
	if err != nil {
		return nil, fmt.Errorf("list genres: %w", err)
	}
	defer rows.Close()
	var out []model.GenreCount
	for rows.Next() {
		var g model.GenreCount
		var first int64
		if err := rows.Scan(&g.Label, &g.Count, &first); err != nil {
			return nil, fmt.Errorf("list genres: %w", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list genres: %w", err)
	}
	return out, nil
}

func (c *Catalog) isOpen() bool {
	_, err := c.writer()
	return err == nil
}
