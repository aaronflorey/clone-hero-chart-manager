package catalog

import (
	"context"
	"log/slog"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
	"golang.org/x/sync/errgroup"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// A sync reads both APIs newest first. The first one walks the whole catalog
// and remembers its page, so that a restart resumes: new charts only push older
// ones further down, and storing a chart twice is harmless. Later ones stop at
// the first page older than the cursor, the start of the last finished run.
// Deleted charts stay; they are rare and merely fail to download.

// DataVersion is the version of the data in the catalog. Raise it when a change
// in parsing needs the stored charts fetched again: a built catalog then fetches
// everything once more while it stays usable. 1 was the first, 2 added Encore
// expert_only, 3 the levels and 4 dropped Encore tiers of instruments without
// notes.
const DataVersion = "4"

const (
	// pageDelay spares the APIs, and keeps Encore from answering 503.
	pageDelay = 150 * time.Millisecond
	// Encore fails concurrent requests; RhythmVerse takes three.
	enchorConcurrency      = 1
	rhythmVerseConcurrency = 3
	// cursorOverlap covers a skewed server clock and charts changed during the
	// previous sync.
	cursorOverlap = 24 * time.Hour
	// resumeMaxAge is how old an unfinished build may be to be resumed.
	resumeMaxAge   = 30 * 24 * time.Hour
	syncPeriod     = 30 * time.Minute
	startupDelay   = 3 * time.Second
	failRetryDelay = 5 * time.Minute
	// pageRetries is how often one page is tried again after an error.
	pageRetries = 2
)

// Weights of the sources in the combined progress; Encore has far more pages.
const (
	rhythmVerseWeight = 0.35
	enchorWeight      = 0.65
)

// PageSource pages through the listing of one provider, newest first.
type PageSource struct {
	// Fetch returns a page, the first being 1.
	Fetch func(ctx context.Context, page int) (model.CatalogPage, error)
	// PerPage is the number of charts of a full page.
	PerPage int
}

// sourceState is the sync of one source.
type sourceState struct {
	name        Source
	pages       PageSource
	concurrency int
	// progress of a full pass, 0..1. Guarded by Syncer.mu, as longRun is.
	progress float64
	// longRun is set during a build or a full refresh, which the UI shows.
	longRun bool
}

// Syncer fills and updates a catalog from the two APIs.
type Syncer struct {
	catalog  *Catalog
	onStatus func(model.CatalogStatus)
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup

	mu             sync.Mutex
	en, rv         sourceState
	syncing        bool
	refreshPending bool

	// emitMu keeps status events in the order they were taken.
	emitMu sync.Mutex
}

// NewSyncer returns a syncer that works until ctx ends or Stop is called.
// onStatus receives every change of status and may be nil.
func NewSyncer(ctx context.Context, c *Catalog, enchor, rhythmVerse PageSource, onStatus func(model.CatalogStatus)) *Syncer {
	ctx, cancel := context.WithCancel(ctx)
	return &Syncer{
		catalog:  c,
		onStatus: onStatus,
		ctx:      ctx,
		cancel:   cancel,
		en:       sourceState{name: SourceEN, pages: enchor, concurrency: enchorConcurrency, progress: 1},
		rv:       sourceState{name: SourceRV, pages: rhythmVerse, concurrency: rhythmVerseConcurrency, progress: 1},
	}
}

// Start syncs shortly after the call and then periodically.
func (s *Syncer) Start() {
	s.spawn(func() {
		timer := time.NewTimer(startupDelay)
		defer timer.Stop()
		ticker := time.NewTicker(syncPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-timer.C:
			case <-ticker.C:
			}
			s.Sync()
		}
	})
}

// Stop cancels running syncs and waits for them.
func (s *Syncer) Stop() {
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
}

// spawn runs f in a goroutine that Stop waits for.
func (s *Syncer) spawn(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() == nil {
		s.wg.Go(f)
	}
}

// Status describes the catalog and the running sync. A catalog that cannot be
// read is empty, and the UI then uses the live APIs.
func (s *Syncer) Status() model.CatalogStatus {
	status, err := s.status()
	if err != nil {
		if s.catalog.isOpen() && s.ctx.Err() == nil {
			slog.Warn("catalog status failed", "error", err)
		}
		return model.CatalogStatus{
			State:    model.CatalogEmpty,
			Progress: 1,
			Sources: model.CatalogSources{
				RV: model.CatalogSourceStatus{Progress: 1},
				EN: model.CatalogSourceStatus{Progress: 1},
			},
		}
	}
	return status
}

func (s *Syncer) status() (model.CatalogStatus, error) {
	var st model.CatalogStatus
	counts, err := s.catalog.sourceCounts(s.ctx)
	if err != nil {
		return st, err
	}
	var values [3]string
	for i, key := range []string{"full_done:rv", "full_done:en", "last_sync"} {
		if values[i], err = s.catalog.meta(s.ctx, key); err != nil {
			return st, err
		}
	}
	rvReady, enReady := values[0] == "1", values[1] == "1"
	st = model.CatalogStatus{
		State:    model.CatalogEmpty,
		Usable:   rvReady && enReady,
		Progress: 1,
		Sources: model.CatalogSources{
			RV: model.CatalogSourceStatus{Ready: rvReady, Progress: 1},
			EN: model.CatalogSourceStatus{Ready: enReady, Progress: 1},
		},
		Counts: counts,
	}
	if st.Usable {
		st.State = model.CatalogReady
	}
	if last, err := strconv.ParseInt(values[2], 10, 64); err == nil {
		st.LastSync = &last
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.syncing {
		st.State = model.CatalogSyncing
		st.Progress = math.Min(1, s.rv.progress*rhythmVerseWeight+s.en.progress*enchorWeight)
		st.Sources.RV.Progress = s.rv.progress
		st.Sources.EN.Progress = s.en.progress
		st.LongRun = s.rv.longRun || s.en.longRun
	}
	return st, nil
}

func (s *Syncer) emit() {
	if s.onStatus == nil {
		return
	}
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	status := s.Status()
	// A stopped syncer reports nothing: its reads are cancelled, which would
	// pass for an empty catalog.
	if s.ctx.Err() == nil {
		s.onStatus(status)
	}
}

// Sync syncs both sources side by side and returns when done. It does nothing
// while a sync is running or the catalog is not open. A failed source is tried
// again a few minutes later and does not hold up the other.
func (s *Syncer) Sync() {
	s.mu.Lock()
	claimed := s.claim()
	s.mu.Unlock()
	if claimed {
		s.run()
	}
}

// claim marks a sync as running, unless one cannot start. The caller holds mu
// and, on true, must call run or release.
func (s *Syncer) claim() bool {
	if s.syncing || s.ctx.Err() != nil || !s.catalog.isOpen() {
		return false
	}
	s.syncing = true
	s.wg.Add(1)
	return true
}

// release ends a claimed sync and reports whether a refresh was asked meanwhile.
func (s *Syncer) release() (refresh bool) {
	defer s.wg.Done()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncing = false
	s.rv.progress, s.en.progress = 1, 1
	refresh, s.refreshPending = s.refreshPending, false
	return refresh
}

// run does a claimed sync.
func (s *Syncer) run() {
	// Stop must also wait for what follows the release.
	s.wg.Add(1)
	defer s.wg.Done()

	ok := s.syncBoth()
	refresh := s.release()
	s.emit()
	if !ok {
		s.spawn(s.retry)
	}
	if refresh {
		if err := s.RefreshAll(); err != nil {
			slog.Warn("catalog refresh failed", "error", err)
		}
	}
}

func (s *Syncer) retry() {
	if sleep(s.ctx, failRetryDelay) == nil {
		s.Sync()
	}
}

// syncBoth reports whether both sources synced.
func (s *Syncer) syncBoth() bool {
	if err := s.backfillForDataVersion(); err != nil {
		slog.Warn("catalog backfill check failed", "error", err)
		return false
	}
	status := s.Status()
	s.mu.Lock()
	for _, src := range []struct {
		state *sourceState
		ready bool
	}{{&s.en, status.Sources.EN.Ready}, {&s.rv, status.Sources.RV.Ready}} {
		src.state.progress = 0
		if src.ready {
			src.state.progress = 1
		}
	}
	s.mu.Unlock()
	s.emit()

	var (
		wg     sync.WaitGroup
		failed [2]bool
	)
	for i, src := range []*sourceState{&s.en, &s.rv} {
		wg.Go(func() {
			defer errorreport.RecoverAndRepanicWithTags("catalog.sync", "catalog")
			if err := s.syncSource(src); err != nil {
				failed[i] = true
				if s.ctx.Err() != nil {
					return
				}
				slog.Warn("catalog sync failed", "source", src.name, "error", err)
			}
		})
	}
	wg.Wait()
	if failed[0] || failed[1] {
		return false
	}
	// The data is complete in the current version, so no backfill is due.
	for _, kv := range [][2]string{{"last_sync", nowMs()}, {"data_version", DataVersion}} {
		if err := s.catalog.setMeta(s.ctx, kv[0], kv[1]); err != nil {
			slog.Warn("catalog sync not recorded", "error", err)
			return false
		}
	}
	return true
}

func nowMs() string {
	return strconv.FormatInt(time.Now().UnixMilli(), 10)
}

func (s *Syncer) resetCursors() error {
	for _, key := range []string{"cursor:rv", "cursor:en"} {
		if err := s.catalog.setMeta(s.ctx, key, "0"); err != nil {
			return err
		}
	}
	return nil
}

// backfillForDataVersion makes a built catalog of an older data version fetch
// everything again, updating the rows in place. The version is stored only
// after a successful sync, so an interrupted backfill continues.
func (s *Syncer) backfillForDataVersion() error {
	var values [3]string
	for i, key := range []string{"data_version", "full_done:rv", "full_done:en"} {
		v, err := s.catalog.meta(s.ctx, key)
		if err != nil {
			return err
		}
		values[i] = v
	}
	if values[0] == DataVersion || (values[1] != "1" && values[2] != "1") {
		return nil
	}
	return s.resetCursors()
}

// RefreshAll starts a sync that walks both databases from the start, updating
// the rows in place. While a sync runs, which would overwrite the cursors, the
// refresh waits for its end.
func (s *Syncer) RefreshAll() error {
	// The sync is claimed before the reset, so that none can start in between
	// and overwrite the cursors.
	s.mu.Lock()
	claimed := s.claim()
	if !claimed && s.syncing {
		s.refreshPending = true
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if err := s.resetCursors(); err != nil {
		if claimed {
			s.release()
		}
		return err
	}
	if claimed {
		// The claim keeps Stop waiting until run has counted itself.
		go s.run()
	}
	return nil
}

func (s *Syncer) syncSource(src *sourceState) error {
	done, err := s.catalog.meta(s.ctx, "full_done:"+string(src.name))
	if err != nil {
		return err
	}
	if done == "1" {
		return s.deltaSync(src)
	}
	s.setLongRun(src, true)
	defer s.setLongRun(src, false)
	return s.fullBuild(src)
}

func (s *Syncer) setLongRun(src *sourceState, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	src.longRun = on
}

func (s *Syncer) setProgress(src *sourceState, progress float64) {
	s.mu.Lock()
	src.progress = progress
	s.mu.Unlock()
}

// deltaSync brings a built source up to date. With the cursor at 0 it walks the
// whole database like a build and reports its progress.
func (s *Syncer) deltaSync(src *sourceState) error {
	cursorKey := "cursor:" + string(src.name)
	raw, err := s.catalog.meta(s.ctx, cursorKey)
	if err != nil {
		return err
	}
	last, _ := strconv.ParseInt(raw, 10, 64)
	full := last == 0
	cursor := last - cursorOverlap.Milliseconds()
	start := nowMs()
	concurrency := 1
	if full {
		concurrency = src.concurrency
		s.setLongRun(src, true)
		s.setProgress(src, 0)
		s.emit()
	}
	err = s.walk(src, 1, concurrency, func(_ int, items []model.CatalogItem) (bool, error) {
		if err := s.catalog.Upsert(s.ctx, src.name, items); err != nil {
			return false, err
		}
		for _, it := range items {
			if full || it.ModifiedMs >= cursor {
				return false, nil
			}
		}
		return true, nil
	}, func(page, total int) {
		if full {
			s.setProgress(src, math.Min(0.99, float64(page)/float64(total)))
			s.emit()
		}
	})
	s.setLongRun(src, false)
	s.setProgress(src, 1)
	s.emit()
	if err != nil {
		return err
	}
	return s.catalog.setMeta(s.ctx, cursorKey, start)
}

// fullBuild fetches a whole source, resuming an interrupted build.
func (s *Syncer) fullBuild(src *sourceState) error {
	pageKey, startedKey := "build_page:"+string(src.name), "build_started:"+string(src.name)
	started, err := s.catalog.meta(s.ctx, startedKey)
	if err != nil {
		return err
	}
	resume, err := s.catalog.meta(s.ctx, pageKey)
	if err != nil {
		return err
	}
	startPage := 1
	startedMs, parseErr := strconv.ParseInt(started, 10, 64)
	if resume != "" && parseErr == nil && time.Since(time.UnixMilli(startedMs)) < resumeMaxAge {
		page, _ := strconv.Atoi(resume)
		startPage = max(1, page+1)
		slog.Info("catalog build resumes", "source", src.name, "page", startPage)
	} else {
		if err := s.catalog.setMeta(s.ctx, startedKey, nowMs()); err != nil {
			return err
		}
		if err := s.catalog.deleteMeta(s.ctx, pageKey); err != nil {
			return err
		}
	}

	err = s.walk(src, startPage, src.concurrency, func(page int, items []model.CatalogItem) (bool, error) {
		if err := s.catalog.Upsert(s.ctx, src.name, items); err != nil {
			return false, err
		}
		return false, s.catalog.setMeta(s.ctx, pageKey, strconv.Itoa(page))
	}, func(page, total int) {
		s.setProgress(src, math.Min(1, float64(page)/float64(total)))
		s.emit()
	})
	if err != nil {
		return err
	}

	// The cursor is the start of the build, also a resumed one, so that the
	// first delta sync picks up what changed while building.
	cursor, err := s.catalog.meta(s.ctx, startedKey)
	if err != nil {
		return err
	}
	if cursor == "" {
		cursor = nowMs()
	}
	for _, kv := range [][2]string{{"cursor:" + string(src.name), cursor}, {"full_done:" + string(src.name), "1"}} {
		if err := s.catalog.setMeta(s.ctx, kv[0], kv[1]); err != nil {
			return err
		}
	}
	for _, key := range []string{pageKey, startedKey} {
		if err := s.catalog.deleteMeta(s.ctx, key); err != nil {
			return err
		}
	}
	s.setProgress(src, 1)
	s.emit()
	return nil
}

// walk fetches the pages of a source from start on, concurrency at a time, and
// hands them to store in order until it reports done, a page is empty or the
// pages run out. batchDone follows every stored batch with its last page and
// the number of pages.
func (s *Syncer) walk(
	src *sourceState,
	start, concurrency int,
	store func(page int, items []model.CatalogItem) (done bool, err error),
	batchDone func(page, total int),
) error {
	// total is a guess until the first page tells it.
	total, known := start, false
	for first := start; first <= total; first += concurrency {
		last := first + concurrency - 1
		if known {
			last = min(last, total)
		}
		pages := make([]model.CatalogPage, last-first+1)
		g, ctx := errgroup.WithContext(s.ctx)
		for i := range pages {
			g.Go(func() (err error) {
				defer errorreport.RecoverAndRepanicWithTags("catalog.fetch", "catalog")
				pages[i], err = fetchWithRetry(ctx, src.pages, first+i)
				return err
			})
		}
		if err := g.Wait(); err != nil {
			return err
		}
		for i, p := range pages {
			if !known {
				total, known = max(1, (p.Found+src.pages.PerPage-1)/src.pages.PerPage), true
			}
			// The listing can end before its count says.
			if len(p.Items) == 0 {
				return nil
			}
			done, err := store(first+i, p.Items)
			if err != nil || done {
				return err
			}
		}
		batchDone(last, total)
		if first+concurrency <= total {
			if err := sleep(s.ctx, pageDelay); err != nil {
				return err
			}
		}
	}
	return nil
}

// fetchWithRetry rides out network errors and timeouts.
func fetchWithRetry(ctx context.Context, src PageSource, page int) (model.CatalogPage, error) {
	for attempt := 0; ; attempt++ {
		res, err := src.Fetch(ctx, page)
		if err == nil || attempt >= pageRetries {
			return res, err
		}
		slog.Warn("catalog page failed, retrying", "page", page, "error", err)
		if err := sleep(ctx, time.Duration(attempt*2+1)*time.Second); err != nil {
			return res, err
		}
	}
}

// sleep waits for d unless ctx ends first.
func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
