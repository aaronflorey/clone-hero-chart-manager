package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// Chorus Encore (enchor.us) holds only Clone Hero charts. song_length is in
// milliseconds; a difficulty of -1 means the part is not charted.

const (
	enchorAPIURL   = "https://api.enchor.us"
	enchorFilesURL = "https://files.enchor.us"

	// Without a timeout one stalled request hangs the serial catalog build.
	enchorTimeout    = 30 * time.Second
	enchorRetries    = 2
	enchorRetryDelay = 350 * time.Millisecond
)

// EnchorCatalogPerPage is the catalog page size; the API rejects 300 and more.
const EnchorCatalogPerPage = 250

// Enchor is a client of Chorus Encore.
type Enchor struct {
	apiURL   string
	filesURL string
}

// NewEnchor returns a client of the API and file host at the given URLs; an
// empty URL means the public one.
func NewEnchor(apiURL, filesURL string) *Enchor {
	return &Enchor{apiURL: orDefault(apiURL, enchorAPIURL), filesURL: orDefault(filesURL, enchorFilesURL)}
}

// search posts a search and returns the charts and the number of matches. Its
// front end drops requests under load, so 503 and 429 are retried.
func (c *Enchor) search(ctx context.Context, query map[string]any) (charts []any, found *int, err error) {
	body, err := json.Marshal(query)
	if err != nil {
		return nil, nil, fmt.Errorf("encode Chorus Encore search: %w", err)
	}
	var res response
	for attempt := 0; ; attempt++ {
		res, err = send(ctx, request{
			method: "POST",
			url:    c.apiURL + "/search",
			headers: map[string]string{
				"Accept":       "application/json",
				"Content-Type": "application/json",
				"User-Agent":   browserUserAgent,
			},
			body:    body,
			timeout: enchorTimeout,
		})
		if err != nil {
			return nil, nil, err
		}
		if res.status != 503 && res.status != 429 || attempt >= enchorRetries {
			break
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(enchorRetryDelay * time.Duration(attempt+1)):
		}
	}
	if !res.ok() {
		return nil, nil, fmt.Errorf("Chorus Encore API returned HTTP %d", res.status)
	}
	doc, err := res.json()
	if err != nil {
		return nil, nil, fmt.Errorf("Chorus Encore API: %w", err)
	}
	charts, _ = asObject(doc).get("data").([]any)
	if n, ok := asObject(doc).get("found").(float64); ok {
		found = new(int(n))
	}
	return charts, found, nil
}

// Encore has no download counts, so that sort is left to the server.
var enchorSortType = map[model.SortKey]string{
	model.SortTitle:  "name",
	model.SortArtist: "artist",
	model.SortLength: "length",
	model.SortNewest: "modifiedTime",
}

// Search returns one page of the matching charts, or of the whole catalog when
// text is blank. The server filters only by one instrument and difficulty.
func (c *Enchor) Search(ctx context.Context, text string, page, records int, filters *model.SearchFilters, sort model.SortKey, dir model.SortDir) (model.SearchResponse, error) {
	query := map[string]any{"search": text, "page": page, "per_page": records}
	// With a text these filters change the matching itself and lose exact hits;
	// the UI applies the instrument to the results instead.
	if songid.Trim(text) == "" && filters != nil {
		if len(filters.Instrument) > 0 {
			query["instrument"] = filters.Instrument[0]
		}
		if len(filters.Difficulty) > 0 {
			query["difficulty"] = filters.Difficulty[0]
		}
	}
	if field, ok := enchorSortType[sort]; ok {
		if dir == "" {
			dir = model.SortDefaultDir[sort]
		}
		query["sort"] = map[string]any{"type": field, "direction": dir}
	}

	charts, found, err := c.search(ctx, query)
	if err != nil {
		return model.SearchResponse{}, err
	}
	// The API sometimes repeats a chart, and duplicate keys break the UI's list.
	seen := map[string]bool{}
	songs := make([]model.SongResult, 0, len(charts))
	for _, chart := range charts {
		if song := c.song(asObject(chart)); !seen[song.Key] {
			seen[song.Key] = true
			songs = append(songs, song)
		}
	}
	total := len(songs)
	if found != nil {
		total = *found
	}
	return model.SearchResponse{Songs: songs, TotalFiltered: total, Page: page, Records: records}, nil
}

// CatalogPage returns a page of the whole catalog, most recently changed first.
// Call it serially: the API answers concurrent requests with 503.
func (c *Enchor) CatalogPage(ctx context.Context, page int) (model.CatalogPage, error) {
	charts, found, err := c.search(ctx, map[string]any{
		"search":   "",
		"page":     page,
		"per_page": EnchorCatalogPerPage,
		"sort":     map[string]any{"type": "modifiedTime", "direction": "desc"},
	})
	if err != nil {
		return model.CatalogPage{}, err
	}
	items := make([]model.CatalogItem, 0, len(charts))
	seen := map[string]bool{}
	for _, raw := range charts {
		chart := asObject(raw)
		// chartId survives chart updates, md5 does not.
		uid := textOr(coalesce(chart.get("chartId"), chart.get("md5")), "")
		if uid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		song := c.song(chart)
		var modified int64
		if song.UpdatedMs != nil {
			modified = *song.UpdatedMs
		}
		items = append(items, model.CatalogItem{UID: uid, ModifiedMs: modified, Song: song})
	}
	result := model.CatalogPage{Items: items}
	if found != nil {
		result.Found = *found
	}
	return result, nil
}

var levelLetter = map[string]string{"easy": "e", "medium": "m", "hard": "h", "expert": "x"}

var vocalPartRe = regexp.MustCompile(songid.FoldASCII("vocal") + `|` + songid.FoldASCII("harm"))

// noteCountLevels reads notesData.noteCounts, which lists every charted
// difficulty of every instrument. Both results are nil without that data.
func noteCountLevels(notes object) (expertOnly *bool, levels *string) {
	counts, ok := notes.get("noteCounts").([]any)
	if !ok || len(counts) == 0 {
		return nil, nil
	}
	reduced := false
	found := map[string]bool{}
	for _, raw := range counts {
		entry := asObject(raw)
		difficulty, _ := entry.get("difficulty").(string)
		letter := levelLetter[difficulty]
		reduced = reduced || letter != "" && letter != "x"
		if vocalPartRe.MatchString(textOr(entry.get("instrument"), "")) {
			continue
		}
		if n, ok := entry.get("count").(float64); ok && n <= 0 {
			continue
		}
		if letter != "" {
			found[letter] = true
		}
	}
	return new(!reduced), new(joinLevels(found))
}

func encoreTier(v any) *int {
	n, ok := v.(float64)
	if !ok || n < 0 {
		return nil
	}
	return new(int(min(n, 6)))
}

// encoreDifficulties reads the diff_* tiers, dropping those of instruments the
// chart has no notes for: charters often leave every diff_* at its default.
func encoreDifficulties(c, notes object) model.InstrumentDifficulties {
	d := model.InstrumentDifficulties{
		Guitar:    encoreTier(c.get("diff_guitar")),
		Bass:      encoreTier(c.get("diff_bass")),
		Drums:     encoreTier(c.get("diff_drums")),
		Vocals:    encoreTier(c.get("diff_vocals")),
		Keys:      encoreTier(c.get("diff_keys")),
		GuitarGHL: encoreTier(c.get("diff_guitarghl")),
		BassGHL:   encoreTier(c.get("diff_bassghl")),
		Band:      encoreTier(c.get("diff_band")),
	}
	if d.Drums == nil {
		d.Drums = encoreTier(c.get("diff_drums_real"))
	}
	instruments, _ := notes.get("instruments").([]any)
	if len(instruments) == 0 {
		return d
	}
	has := map[any]bool{}
	for _, name := range instruments {
		if s, ok := name.(string); ok {
			has[s] = true
		}
	}
	for name, tier := range map[string]**int{
		"guitar": &d.Guitar, "bass": &d.Bass, "drums": &d.Drums, "keys": &d.Keys,
		"guitarghl": &d.GuitarGHL, "bassghl": &d.BassGHL,
	} {
		if !has[name] {
			*tier = nil
		}
	}
	if notes.get("hasVocals") == false {
		d.Vocals = nil
	}
	return d
}

func (c *Enchor) song(chart object) model.SongResult {
	md5 := textOr(chart.get("md5"), "")
	notes := asObject(chart.get("notesData"))
	expertOnly, levels := noteCountLevels(notes)

	song := model.SongResult{
		Key:          "enchor:" + textOr(chart.get("chartId"), md5),
		SongID:       optionalInt(chart.get("chartId")),
		Title:        textOr(chart.get("name"), "Unknown title"),
		Artist:       textOr(chart.get("artist"), "Unknown artist"),
		Album:        textOr(chart.get("album"), ""),
		Genre:        textOr(chart.get("genre"), ""),
		Difficulties: encoreDifficulties(chart, notes),
		ExpertOnly:   expertOnly,
		Levels:       levels,
		Source:       new("Chorus Encore"),
		GameFormat:   new("sng"),
		GameFormats:  []string{"sng"},
	}
	if year, ok := leadingInt(textOr(chart.get("year"), "")); ok {
		song.Year = &year
	}
	if ms, ok := chart.get("song_length").(float64); ok {
		song.LengthSeconds = new(math.Floor(ms/1000 + 0.5))
	}
	// Raw, with any <color> tags: the UI renders them.
	if v := chart.get("charter"); v != nil {
		song.Charter = new(text(v))
	}
	if art := textOr(chart.get("albumArtMd5"), ""); art != "" {
		song.AlbumArtURL = new(c.filesURL + "/" + art + ".jpg")
	}
	if md5 != "" {
		song.DownloadURL = new(c.filesURL + "/" + md5 + ".sng")
		// The site's chart/:hash route takes the md5.
		song.DownloadPageURL = new("https://www.enchor.us/chart/" + md5)
	}
	// The folder above the chart is the charter's collection.
	if folder := chart.get("parentFolderId"); truthy(folder) {
		song.DriveFolderURL = new("https://drive.google.com/open?id=" + text(folder))
	}
	if modified, ok := chart.get("modifiedTime").(string); ok {
		if ms, ok := dateMillis(modified); ok {
			song.UpdatedMs = &ms
		}
	}
	return song
}
