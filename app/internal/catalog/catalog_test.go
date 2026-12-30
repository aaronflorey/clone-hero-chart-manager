package catalog_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/catalog"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

func ptr[T any](v T) *T { return &v }

func open(t *testing.T, path, seed string) *catalog.Catalog {
	t.Helper()
	c := catalog.New(path)
	if err := c.Open(t.Context(), seed); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func item(uid, artist, title string, modified int64, edit ...func(*model.SongResult)) model.CatalogItem {
	s := model.SongResult{Key: uid, Artist: artist, Title: title}
	for _, f := range edit {
		f(&s)
	}
	return model.CatalogItem{UID: uid, ModifiedMs: modified, Song: s}
}

// listing is a provider whose listing is served perPage items at a time.
type listing struct {
	mu      sync.Mutex
	items   []model.CatalogItem
	perPage int
	fetched []int
	// before runs ahead of every page; its error fails the page.
	before func(page int) error
}

func (l *listing) source() catalog.PageSource {
	return catalog.PageSource{PerPage: l.perPage, Fetch: func(ctx context.Context, page int) (model.CatalogPage, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.before != nil {
			if err := l.before(page); err != nil {
				return model.CatalogPage{}, err
			}
		}
		if err := ctx.Err(); err != nil {
			return model.CatalogPage{}, err
		}
		l.fetched = append(l.fetched, page)
		from := min((page-1)*l.perPage, len(l.items))
		return model.CatalogPage{Items: l.items[from:min(from+l.perPage, len(l.items))], Found: len(l.items)}, nil
	}}
}

func numbered(n int, prefix string, modified int64) []model.CatalogItem {
	items := make([]model.CatalogItem, n)
	for i := range items {
		id := prefix + strconv.Itoa(i)
		items[i] = item(id, "artist "+id, "title "+id, modified-int64(i))
	}
	return items
}

func syncOnce(t *testing.T, c *catalog.Catalog, en, rv *listing, onStatus func(model.CatalogStatus)) model.CatalogStatus {
	t.Helper()
	s := catalog.NewSyncer(t.Context(), c, en.source(), rv.source(), onStatus)
	defer s.Stop()
	s.Sync()
	return s.Status()
}

// build fills a catalog with the given charts and marks both sources as built.
func build(t *testing.T, path string, en, rv []model.CatalogItem) *catalog.Catalog {
	t.Helper()
	c := open(t, path, "")
	syncOnce(t, c, &listing{items: en, perPage: 100}, &listing{items: rv, perPage: 100}, nil)
	return c
}

func keys(t *testing.T, c *catalog.Catalog, q model.CatalogQuery) []string {
	t.Helper()
	if q.Database == "" {
		q.Database = model.DatabaseBoth
	}
	if q.System == "" {
		q.System = model.SystemAll
	}
	if q.Records == 0 {
		q.Records = 50
	}
	res, err := c.Query(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range res.Songs {
		out = append(out, s.Key)
	}
	if res.TotalFiltered != len(out) {
		t.Errorf("total = %d with %d songs", res.TotalFiltered, len(out))
	}
	return out
}

func TestQuery(t *testing.T) {
	c := build(t, filepath.Join(t.TempDir(), "catalog.db"),
		[]model.CatalogItem{
			item("shared-en", "Muse", "Uprising", 10),
			item("acdc", "AC/DC", "Thunder", 20, func(s *model.SongResult) {
				s.Levels = ptr("emhx")
				s.Difficulties.Drums = ptr(5)
				s.GameFormat = ptr("ch")
			}),
			item("tribute", "The Metallica-Tribute", "100% One", 30, func(s *model.SongResult) {
				s.ExpertOnly = ptr(true)
				s.Charter = ptr("<color=#f00>Green</color>Guy")
				s.DownloadURL = ptr("https://MEGA.nz/file")
			}),
		},
		[]model.CatalogItem{
			item("shared-rv", "muse ", "UPRISING", 40, func(s *model.SongResult) {
				s.Downloads = ptr(7)
				s.GameFormat = ptr("rb3xbox")
				s.DownloadPageURL = ptr("https://example.org/a")
			}),
			item("metallica", "Metallica", "One (2x Bass Pedal)", 50, func(s *model.SongResult) {
				s.GameFormat = ptr("ps")
				s.Official = true
			}),
		})

	for _, tc := range []struct {
		name string
		q    model.CatalogQuery
		want []string
	}{
		{"one row per chart, Encore preferred", model.CatalogQuery{}, []string{"metallica", "tribute", "acdc", "shared-en"}},
		{"RhythmVerse preferred by downloads", model.CatalogQuery{Sort: model.SortDownloads}, []string{"shared-rv", "acdc", "metallica", "tribute"}},
		{"system restricts only RhythmVerse", model.CatalogQuery{Database: model.DatabaseRhythmVerse, System: model.SystemRB3}, []string{"shared-rv"}},
		{"artist matches whole words", model.CatalogQuery{Artist: "metallica"}, []string{"metallica", "tribute"}},
		{"artist across separators", model.CatalogQuery{Artist: "DC"}, []string{"acdc"}},
		{"artist phrase across separators", model.CatalogQuery{Artist: "ac dc"}, []string{"acdc"}},
		{"artist inside a word", model.CatalogQuery{Artist: "Metal"}, nil},
		{"text needs every word, % is literal", model.CatalogQuery{Text: " 100%  tribute "}, []string{"tribute"}},
		{"charter without tags", model.CatalogQuery{Charter: "greenguy"}, []string{"tribute"}},
		{"expert only falls back without levels", model.CatalogQuery{Reductions: model.ReductionsExpert}, []string{"tribute"}},
		{"levels", model.CatalogQuery{Levels: []string{"e", "x", "nonsense"}}, []string{"acdc"}},
		{"narrowed tier needs a charted instrument", model.CatalogQuery{DiffMin: ptr(5)}, []string{"acdc"}},
		{"chosen instrument outside the range", model.CatalogQuery{Instruments: []string{"drums"}, DiffMax: ptr(4)}, nil},
		{"direct downloads", model.CatalogQuery{DirectOnly: true}, nil},
		{"direct downloads from RhythmVerse", model.CatalogQuery{DirectOnly: true, Database: model.DatabaseRhythmVerse}, []string{"shared-rv"}},
		{"updated range", model.CatalogQuery{UpdatedFrom: ptr(int64(20)), UpdatedTo: ptr(int64(30))}, []string{"tribute", "acdc"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := keys(t, c, tc.q); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDateRangeTiesAreOldestFirst(t *testing.T) {
	c := build(t, filepath.Join(t.TempDir(), "catalog.db"), []model.CatalogItem{
		item("c", "Muse", "C", 30),
		item("a", "Muse", "A", 10),
		item("d", "Muse", "D", 40),
		item("b", "Muse", "B", 20),
	}, nil)

	// A short page comes out of the sort index, a long one is sorted.
	for records, want := range map[int][]string{2: {"a", "b"}, 50: {"a", "b", "c", "d"}} {
		for _, sort := range []model.SortKey{model.SortDownloads, model.SortLength} {
			res, err := c.Query(t.Context(), model.CatalogQuery{
				Database: model.DatabaseBoth, System: model.SystemAll, Sort: sort,
				UpdatedFrom: ptr(int64(1)), Records: records,
			})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range res.Songs {
				got = append(got, s.Key)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s with %d records: %v, want %v", sort, records, got, want)
			}
		}
	}
}

func TestGenresMergeSpellings(t *testing.T) {
	genre := func(g string) func(*model.SongResult) {
		return func(s *model.SongResult) { s.Genre = g }
	}
	c := build(t, filepath.Join(t.TempDir(), "catalog.db"), []model.CatalogItem{
		item("1", "a", "1", 1, genre("Pop")),
		item("2", "a", "2", 2, genre("rock")),
		item("3", "a", "3", 3, genre(" Rock ")),
		item("4", "a", "4", 4, genre("ROCK")),
		item("5", "a", "5", 5, genre("  ")),
	}, nil)

	got, err := c.Genres(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// The label is the spelling of the first stored chart of the genre.
	want := []model.GenreCount{{Label: "rock", Count: 3}, {Label: "Pop", Count: 1}}
	if !slices.Equal(got, want) {
		t.Errorf("genres = %+v, want %+v", got, want)
	}
}

func TestOwnedSongsAndCachedCounts(t *testing.T) {
	c := build(t, filepath.Join(t.TempDir(), "catalog.db"), []model.CatalogItem{
		item("a", "Ado", "Show", 2),
		item("b", "Ado", "Show (2x)", 1),
	}, nil)
	q := model.CatalogQuery{ExcludeOwned: true}
	if got := keys(t, c, q); len(got) != 2 {
		t.Fatalf("before owning: %v", got)
	}
	if err := c.SetOwned([]string{"ado|show", "ado|show"}); err != nil {
		t.Fatal(err)
	}
	if got := keys(t, c, q); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("after owning: %v", got)
	}
	if err := c.Upsert(t.Context(), catalog.SourceEN, []model.CatalogItem{item("c", "Ado", "New", 3)}); err != nil {
		t.Fatal(err)
	}
	if got := keys(t, c, q); !slices.Equal(got, []string{"c", "b"}) {
		t.Fatalf("after storing: %v", got)
	}
	if err := c.SetOwned(nil); err != nil {
		t.Fatal(err)
	}
	if got := keys(t, c, q); len(got) != 3 {
		t.Fatalf("after clearing: %v", got)
	}
}

func TestReadiness(t *testing.T) {
	c := open(t, filepath.Join(t.TempDir(), "catalog.db"), "")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	// RhythmVerse fails once Encore is built.
	enBuilt := make(chan struct{})
	var once sync.Once
	rv := &listing{perPage: 1, before: func(int) error {
		<-enBuilt
		stop()
		return ctx.Err()
	}}
	en := &listing{items: numbered(1, "en", 100), perPage: 1}
	s := catalog.NewSyncer(ctx, c, en.source(), rv.source(), func(st model.CatalogStatus) {
		if st.Sources.EN.Ready {
			once.Do(func() { close(enBuilt) })
		}
	})
	s.Sync()
	s.Stop()

	for database, ready := range map[model.Database]bool{
		model.DatabaseEnchor: true, model.DatabaseRhythmVerse: false, model.DatabaseBoth: false,
	} {
		_, err := c.Query(t.Context(), model.CatalogQuery{Database: database, System: model.SystemAll})
		if ready && err != nil {
			t.Errorf("%s: %v", database, err)
		}
		if !ready && (err == nil || err.Error() != "Catalog is not ready yet") {
			t.Errorf("%s: error = %v", database, err)
		}
	}
}

func TestSyncResumesBuildAndThenFetchesOnlyChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.db")
	c := open(t, path, "")
	const old = int64(1_000_000_000_000)
	en := &listing{items: numbered(5, "en", old), perPage: 1}
	rv := &listing{items: numbered(2, "rv", old), perPage: 1}

	ctx, cancel := context.WithCancel(t.Context())
	en.before = func(page int) error {
		if page == 3 {
			cancel()
		}
		return ctx.Err()
	}
	first := catalog.NewSyncer(ctx, c, en.source(), rv.source(), nil)
	first.Sync()
	first.Stop()

	en.before, en.fetched = nil, nil
	st := syncOnce(t, c, en, rv, nil)
	if !slices.Equal(en.fetched, []int{3, 4, 5}) {
		t.Errorf("resumed build fetched %v", en.fetched)
	}
	if !st.Usable || st.State != model.CatalogReady || st.Counts != (model.CatalogCounts{RV: 2, EN: 5}) || st.LastSync == nil {
		t.Errorf("status = %+v", st)
	}

	// Everything listed is older than the cursor, so one page is enough.
	en.fetched = nil
	syncOnce(t, c, en, rv, nil)
	if !slices.Equal(en.fetched, []int{1}) {
		t.Errorf("delta sync fetched %v", en.fetched)
	}
}

func TestRefreshAllWalksEverythingAndReportsProgress(t *testing.T) {
	c := open(t, filepath.Join(t.TempDir(), "catalog.db"), "")
	en := &listing{items: numbered(3, "en", 1000), perPage: 1}
	rv := &listing{items: numbered(7, "rv", 1000), perPage: 1}
	syncOnce(t, c, en, rv, nil)
	en.fetched, rv.fetched = nil, nil

	finished := make(chan struct{})
	var mu sync.Mutex
	var long, done bool
	s := catalog.NewSyncer(t.Context(), c, en.source(), rv.source(), func(st model.CatalogStatus) {
		mu.Lock()
		defer mu.Unlock()
		long = long || st.LongRun
		if long && !done && st.State == model.CatalogReady {
			done = true
			close(finished)
		}
	})
	if err := s.RefreshAll(); err != nil {
		t.Fatal(err)
	}
	<-finished
	s.Stop()
	slices.Sort(rv.fetched)
	if !slices.Equal(en.fetched, []int{1, 2, 3}) || !slices.Equal(rv.fetched, []int{1, 2, 3, 4, 5, 6, 7}) {
		t.Errorf("fetched en %v, rv %v", en.fetched, rv.fetched)
	}
}

func rawExec(t *testing.T, path string, statements ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, s := range statements {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
}

// snapshot builds a gzipped catalog holding one chart of the given data version.
func snapshot(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "seed.db")
	c := build(t, path, []model.CatalogItem{item("seeded", "a", "b", 1)}, nil)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	rawExec(t, path, fmt.Sprintf(`UPDATE meta SET value = '%s' WHERE key = 'data_version'`, version))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := os.Create(path + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	zw := gzip.NewWriter(gz)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return path + ".gz"
}

func TestOpenWithSnapshot(t *testing.T) {
	current := snapshot(t, catalog.DataVersion)
	older := snapshot(t, "3")
	// existing returns a catalog with its own chart and a measured loudness.
	existing := func(t *testing.T, statements ...string) string {
		path := filepath.Join(t.TempDir(), "catalog.db")
		c := build(t, path, []model.CatalogItem{item("own", "a", "b", 1)}, nil)
		if err := c.SetLoudness(t.Context(), "song", model.Loudness{LUFS: -9, Peak: 0.5}, "sig"); err != nil {
			t.Fatal(err)
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		rawExec(t, path, statements...)
		return path
	}
	const outdated = `UPDATE meta SET value = '3' WHERE key = 'data_version'`

	for _, tc := range []struct {
		name     string
		path     func(*testing.T) string
		seed     string
		want     string
		loudness bool
	}{
		{"first start", func(t *testing.T) string { return filepath.Join(t.TempDir(), "catalog.db") }, current, "seeded", false},
		{"same version is kept", func(t *testing.T) string { return existing(t) }, current, "own", true},
		{"outdated version is replaced", func(t *testing.T) string { return existing(t, outdated) }, current, "seeded", true},
		{"unfinished refresh is replaced", func(t *testing.T) string {
			return existing(t, `UPDATE meta SET value = '0' WHERE key = 'cursor:rv'`)
		}, current, "seeded", true},
		{"older snapshot is not used", func(t *testing.T) string { return existing(t, outdated) }, older, "own", true},
		{"damaged file is replaced", func(t *testing.T) string {
			path := filepath.Join(t.TempDir(), "catalog.db")
			if err := os.WriteFile(path, []byte("not a database, but long enough to be read as one"), 0o600); err != nil {
				t.Fatal(err)
			}
			return path
		}, current, "seeded", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := open(t, tc.path(t), tc.seed)
			if got := keys(t, c, model.CatalogQuery{Database: model.DatabaseEnchor}); !slices.Equal(got, []string{tc.want}) {
				t.Errorf("charts = %v, want %s", got, tc.want)
			}
			l, sig, found, err := c.Loudness(t.Context(), "song")
			if err != nil || found != tc.loudness || (found && (l.LUFS != -9 || sig != "sig")) {
				t.Errorf("loudness = %+v %q %v %v", l, sig, found, err)
			}
		})
	}
}

func TestOpenMigratesOlderSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.db")
	c := build(t, path, []model.CatalogItem{
		item("old", "Ado", "Show", 1),
		item("new", "ado", "show", 2),
	}, nil)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	rawExec(t, path,
		`DROP INDEX idx_charts_dedupe`, `DROP INDEX idx_charts_normkey`,
		`ALTER TABLE charts DROP COLUMN merge_key`, `ALTER TABLE charts DROP COLUMN norm_key`, `ALTER TABLE charts DROP COLUMN levels`)

	c = open(t, path, "")
	if err := c.SetOwned([]string{"x|y"}); err != nil {
		t.Fatal(err)
	}
	if got := keys(t, c, model.CatalogQuery{}); !slices.Equal(got, []string{"new"}) {
		t.Errorf("merge keys: %v", got)
	}
	if err := c.SetOwned([]string{"ado|show"}); err != nil {
		t.Fatal(err)
	}
	if got := keys(t, c, model.CatalogQuery{ExcludeOwned: true}); got != nil {
		t.Errorf("norm keys: %v", got)
	}
}

func TestStopDuringSyncReportsNothingMore(t *testing.T) {
	c := open(t, filepath.Join(t.TempDir(), "catalog.db"), "")
	fetching := make(chan struct{}, 2)
	blocked := catalog.PageSource{PerPage: 1, Fetch: func(ctx context.Context, _ int) (model.CatalogPage, error) {
		fetching <- struct{}{}
		<-ctx.Done()
		return model.CatalogPage{}, ctx.Err()
	}}
	var mu sync.Mutex
	var stopping bool
	var late []model.CatalogStatus
	s := catalog.NewSyncer(t.Context(), c, blocked, blocked, func(st model.CatalogStatus) {
		mu.Lock()
		defer mu.Unlock()
		if stopping {
			late = append(late, st)
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Sync()
	}()
	<-fetching
	<-fetching
	mu.Lock()
	stopping = true
	mu.Unlock()
	s.Stop()
	<-done
	if len(late) != 0 {
		t.Errorf("statuses after stop: %+v", late)
	}
}

func TestRefreshAllIsNotLostToAStartingSync(t *testing.T) {
	c := open(t, filepath.Join(t.TempDir(), "catalog.db"), "")
	// One page each, so that a round takes no page delays.
	en := &listing{items: numbered(1, "en", 1000), perPage: 1}
	rv := &listing{items: numbered(1, "rv", 1000), perPage: 1}
	syncOnce(t, c, en, rv, nil)

	for i := range 500 {
		// Only a walk of the whole listing is reported as a long run.
		var long atomic.Bool
		s := catalog.NewSyncer(t.Context(), c, en.source(), rv.source(), func(st model.CatalogStatus) {
			if st.LongRun {
				long.Store(true)
			}
		})
		var wg sync.WaitGroup
		wg.Go(s.Sync)
		wg.Go(func() {
			time.Sleep(time.Duration(i%60) * 5 * time.Microsecond)
			if err := s.RefreshAll(); err != nil {
				t.Error(err)
			}
		})
		wg.Wait()
		for s.Status().State == model.CatalogSyncing {
			time.Sleep(time.Millisecond)
		}
		s.Stop()
		if !long.Load() {
			t.Fatalf("round %d: the refresh was lost", i)
		}
	}
}

// indexes lists the named indexes of a closed catalog.
func indexes(t *testing.T, path string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'index' AND sql IS NOT NULL ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}

// duplicated is a catalog, closed, holding one chart of both databases and two
// versions of another within one.
func duplicated(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "catalog.db")
	c := build(t, path,
		[]model.CatalogItem{item("en", "Muse", "Uprising", 1), item("older", "Ado", "Show", 2), item("newer", "ado", "show", 3)},
		[]model.CatalogItem{item("rv", "muse", "uprising", 4)})
	if err := c.SetLoudness(t.Context(), "song", model.Loudness{LUFS: -9, Peak: 0.5}, "sig"); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenKeepsACatalogWhoseIndexesCannotBeBuilt(t *testing.T) {
	path := duplicated(t)
	all := indexes(t, path)
	// A table holding the name of the last index makes building the indexes
	// fail, as a full disk would.
	rawExec(t, path, `DROP INDEX idx_charts_dedupe`, `DROP INDEX idx_charts_genre`, `CREATE TABLE idx_charts_genre (x)`)

	c := open(t, path, "")
	for sort, want := range map[model.SortKey][]string{
		model.SortRelevance: {"newer", "en"},
		model.SortDownloads: {"rv", "newer"},
	} {
		got := keys(t, c, model.CatalogQuery{Sort: sort})
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("sorted by %s: %v, want %v", sort, got, want)
		}
	}
	if _, _, found, err := c.Loudness(t.Context(), "song"); err != nil || !found {
		t.Errorf("loudness found = %v, %v", found, err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if got := indexes(t, path); slices.Contains(got, "idx_charts_dedupe") {
		t.Errorf("a failed build left indexes behind: %v", got)
	}

	rawExec(t, path, `DROP TABLE idx_charts_genre`)
	if err := open(t, path, "").Close(); err != nil {
		t.Fatal(err)
	}
	if got := indexes(t, path); !slices.Equal(got, all) {
		t.Errorf("indexes after the next open: %v, want %v", got, all)
	}
}

func TestCompactedSnapshotIsIndexedByOpen(t *testing.T) {
	path := duplicated(t)
	all := indexes(t, path)
	if err := catalog.Compact(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if got := indexes(t, path); len(got) != 0 {
		t.Errorf("indexes of the snapshot: %v", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var seed bytes.Buffer
	zw := gzip.NewWriter(&seed)
	zw.Write(data)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	seedPath := filepath.Join(t.TempDir(), "seed.db.gz")
	if err := os.WriteFile(seedPath, seed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	installed := filepath.Join(t.TempDir(), "catalog.db")
	c := open(t, installed, seedPath)
	got := keys(t, c, model.CatalogQuery{})
	slices.Sort(got)
	if !slices.Equal(got, []string{"en", "newer"}) {
		t.Errorf("charts = %v", got)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if got := indexes(t, installed); !slices.Equal(got, all) {
		t.Errorf("indexes = %v, want %v", got, all)
	}
}

func TestOpenKeepsACatalogItCannotReach(t *testing.T) {
	path := duplicated(t)
	// A folder in place of the log makes SQLite fail as a full disk does.
	wal := path + "-wal"
	if err := os.MkdirAll(filepath.Join(wal, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := catalog.New(path)
	if err := c.Open(t.Context(), ""); err == nil {
		t.Error("opened without a log")
	}
	c.Close()
	if err := os.RemoveAll(wal); err != nil {
		t.Fatal(err)
	}
	c = open(t, path, "")
	if _, _, found, err := c.Loudness(t.Context(), "song"); err != nil || !found {
		t.Errorf("loudness found = %v, %v", found, err)
	}
}
