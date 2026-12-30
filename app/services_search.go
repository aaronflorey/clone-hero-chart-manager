package main

import (
	"context"
	"log/slog"
	"net/http"
	"runtime"

	"github.com/auron-labs/mygo"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/audio"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/catalog"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/fetch"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sng"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sources"
)

// Search looks songs up in the online services.
type Search struct {
	rv         *sources.RhythmVerse
	enchor     *sources.Enchor
	spotify    *sources.Spotify
	previewer  *sources.Previewer
	downloader *fetch.Downloader
}

// Search searches one chart database, or both.
func (s *Search) Search(ctx context.Context, text string, page, records int, system model.RhythmVerseSystem, database model.Database,
	filters *model.SearchFilters, sort model.SortKey, sortDir model.SortDir,
) (model.SearchResponse, error) {
	return sources.Search(ctx, s.rv, s.enchor, sources.Query{
		Text: text, Page: page, Records: records, System: system, Database: database,
		Filters: filters, Sort: sort, SortDir: sortDir,
	})
}

// FilterOptions returns the choices of the advanced search.
func (s *Search) FilterOptions(ctx context.Context, system model.RhythmVerseSystem) (model.FilterOptions, error) {
	return s.rv.FilterOptions(ctx, system)
}

// ResolvePlaylist loads the songs of a playlist link.
func (s *Search) ResolvePlaylist(ctx context.Context, url string) model.PlaylistResolveResult {
	return s.spotify.Resolve(ctx, url)
}

// Preview finds a clip of the official recording.
func (s *Search) Preview(ctx context.Context, artist, title string) model.PreviewResult {
	return s.previewer.Preview(ctx, artist, title)
}

// SNGPreview cuts a clip out of a remote .sng chart, or returns null.
func (s *Search) SNGPreview(ctx context.Context, url string) *model.SNGPreview {
	preview := sng.FetchPreview(ctx, http.DefaultClient, mygo.App.Version(), url)
	// The macOS web view cannot play Ogg.
	if preview == nil || runtime.GOOS != "darwin" {
		return preview
	}
	wav, err := audio.OggToWAV(preview.Data)
	if err != nil {
		slog.Warn("convert .sng preview", "url", url, "error", err)
		return nil
	}
	preview.Data, preview.Mime = wav, "audio/wav"
	return preview
}

// ResolveURL follows a link shortener. A link that cannot be followed is
// returned unchanged.
func (s *Search) ResolveURL(ctx context.Context, url string) string {
	return s.downloader.ExpandShortlink(ctx, url)
}

// Catalog queries and updates the local catalog.
type Catalog struct {
	catalog *catalog.Catalog
	syncer  *catalog.Syncer
}

// Status describes the catalog and the running sync.
func (c *Catalog) Status() model.CatalogStatus { return c.syncer.Status() }

// Genres lists the genres of the catalog.
func (c *Catalog) Genres(ctx context.Context) ([]model.GenreCount, error) {
	return c.catalog.Genres(ctx)
}

// Query returns one page of the matching charts.
func (c *Catalog) Query(ctx context.Context, query model.CatalogQuery) (model.SearchResponse, error) {
	return c.catalog.Query(ctx, query)
}

// SetOwned sets the songs a query with excludeOwned hides.
func (c *Catalog) SetOwned(keys []string) {
	// Without a catalog the page filters what it shows itself.
	if err := c.catalog.SetOwned(keys); err != nil {
		slog.Warn("set owned songs", "keys", len(keys), "error", err)
	}
}

// SyncNow fetches what is new and returns when done.
func (c *Catalog) SyncNow() { c.syncer.Sync() }

// RefreshAll starts fetching the whole catalog again.
func (c *Catalog) RefreshAll() error { return c.syncer.RefreshAll() }
