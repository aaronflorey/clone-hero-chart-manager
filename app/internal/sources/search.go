package sources

import (
	"context"
	"log/slog"
	"sync"

	"github.com/auron-labs/mygo/framework/errorreport"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// Query is a live search of the chart databases.
type Query struct {
	Text    string
	Page    int
	Records int
	// System restricts RhythmVerse; empty means Clone Hero.
	System model.RhythmVerseSystem
	// Database is RhythmVerse when empty.
	Database model.Database
	Filters  *model.SearchFilters
	Sort     model.SortKey
	SortDir  model.SortDir
}

// Search searches one database, or both at once and merges their pages.
func Search(ctx context.Context, rv *RhythmVerse, enchor *Enchor, q Query) (model.SearchResponse, error) {
	rhythmVerse := func() (model.SearchResponse, error) {
		return rv.Search(ctx, q.Text, q.Page, q.Records, q.System, q.Filters, q.Sort, q.SortDir)
	}
	encore := func() (model.SearchResponse, error) {
		return enchor.Search(ctx, q.Text, q.Page, q.Records, q.Filters, q.Sort, q.SortDir)
	}
	switch q.Database {
	case model.DatabaseEnchor:
		return encore()
	case model.DatabaseBoth:
	default:
		return rhythmVerse()
	}
	// Only RhythmVerse filters by these; Encore would leak unfiltered charts
	// into the results and inflate the total.
	if f := q.Filters; f != nil && len(f.Genre)+len(f.Year)+len(f.Decade)+len(f.SongLength) > 0 {
		return rhythmVerse()
	}

	var rvPage, enPage model.SearchResponse
	var rvErr, enErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		defer errorreport.RecoverAndRepanicWithTags("search.rhythmverse", "sources")
		rvPage, rvErr = rhythmVerse()
	})
	wg.Go(func() {
		defer errorreport.RecoverAndRepanicWithTags("search.enchor", "sources")
		enPage, enErr = encore()
	})
	wg.Wait()
	// With both down an empty result would read as "nothing found".
	if rvErr != nil && enErr != nil {
		slog.ErrorContext(ctx, "search: Chorus Encore failed", "text", q.Text, "page", q.Page, "error", enErr)
		return model.SearchResponse{}, rvErr
	}
	if rvErr != nil {
		slog.WarnContext(ctx, "search: showing Chorus Encore only", "text", q.Text, "page", q.Page, "error", rvErr)
	}
	if enErr != nil {
		slog.WarnContext(ctx, "search: showing RhythmVerse only", "text", q.Text, "page", q.Page, "error", enErr)
	}
	// Page P is RV[P] plus Encore[P], so the longer catalog sets the number of
	// pages, while the count shown is what can be browsed in both.
	return model.SearchResponse{
		Songs:         songid.MergeBoth(rvPage.Songs, enPage.Songs, q.Sort),
		TotalFiltered: max(rvPage.TotalFiltered, enPage.TotalFiltered),
		ResultCount:   new(rvPage.TotalFiltered + enPage.TotalFiltered),
		Page:          q.Page,
		Records:       q.Records,
	}, nil
}
