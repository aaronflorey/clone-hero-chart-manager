package sources

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// The unofficial RhythmVerse API takes form POSTs to
// /api/<system>/songfiles/{search/live,list}. A difficulty of 0 or null means
// the part is not charted; 1-6 is its tier.

const rhythmVerseURL = "https://rhythmverse.co"

// RVCatalogRecords is the catalog page size. RhythmVerse pages only up to about
// page 249 whatever the size, so this has to cover the whole catalog in that.
const RVCatalogRecords = 700

// A page of 700 records takes seconds; a stalled request must not hang the
// catalog build.
const rvCatalogTimeout = 45 * time.Second

// RhythmVerse is a client of rhythmverse.co.
type RhythmVerse struct {
	baseURL string
}

// NewRhythmVerse returns a client of the API at baseURL, or of rhythmverse.co
// when it is empty.
func NewRhythmVerse(baseURL string) *RhythmVerse {
	return &RhythmVerse{baseURL: orDefault(baseURL, rhythmVerseURL)}
}

// form is an urlencoded body whose fields keep their order.
type form []string

func (f *form) add(name, value string) {
	*f = append(*f, url.QueryEscape(name)+"="+url.QueryEscape(value))
}

var rvDifficulty = map[string]string{"expert": "x", "hard": "h", "medium": "m", "easy": "e"}

// addFilters encodes the filters the way the site serializes its filter form.
func (f *form) addFilters(filters *model.SearchFilters) {
	if filters == nil {
		return
	}
	add := func(name string, values []string) {
		for _, v := range values {
			f.add(name, v)
		}
	}
	add("genre[]", filters.Genre)
	add("instrument[]", filters.Instrument)
	for _, d := range filters.Difficulty {
		f.add("difficulties[]", cmp.Or(rvDifficulty[d], d))
	}
	add("decade[]", filters.Decade)
	add("year[]", filters.Year)
	add("song_length[]", filters.SongLength)
}

// Relevance has no field: the server then uses its own order.
var rvSortField = map[model.SortKey]string{
	model.SortTitle:     "title",
	model.SortArtist:    "artist",
	model.SortLength:    "length",
	model.SortDownloads: "downloads",
	model.SortNewest:    "update_date",
}

func (f *form) addSort(sort model.SortKey, dir model.SortDir) {
	field, ok := rvSortField[sort]
	if !ok {
		return
	}
	order := "DESC"
	if cmp.Or(dir, model.SortDefaultDir[sort]) == model.SortAsc {
		order = "ASC"
	}
	f.add("sort[0][sort_by]", field)
	f.add("sort[0][sort_order]", order)
}

func rvHeaders() map[string]string {
	return map[string]string{
		"Accept":           "application/json, text/javascript, */*; q=0.01",
		"X-Requested-With": "XMLHttpRequest",
		"User-Agent":       browserUserAgent,
	}
}

// songFiles posts to a songfiles endpoint and returns the response's data and
// its songs.
func (c *RhythmVerse) songFiles(ctx context.Context, path string, body form, timeout time.Duration) (object, []any, error) {
	headers := rvHeaders()
	headers["Content-Type"] = "application/x-www-form-urlencoded; charset=UTF-8"
	res, err := send(ctx, request{
		method:  "POST",
		url:     c.baseURL + "/api/" + path,
		headers: headers,
		body:    []byte(strings.Join(body, "&")),
		timeout: timeout,
	})
	if err != nil {
		return object{}, nil, err
	}
	if !res.ok() {
		return object{}, nil, fmt.Errorf("RhythmVerse API vrátilo HTTP %d", res.status)
	}
	doc, err := res.json()
	if err != nil {
		return object{}, nil, fmt.Errorf("RhythmVerse API: %w", err)
	}
	root := asObject(doc)
	if root.get("status") != "success" || !truthy(root.get("data")) {
		return object{}, nil, errors.New("RhythmVerse API: neplatná odpověď")
	}
	data := asObject(root.get("data"))
	songs, _ := data.get("songs").([]any)
	return data, songs, nil
}

func totalFiltered(data object, fallback int) int {
	if n, ok := number(asObject(data.get("records")).get("total_filtered")); ok {
		return int(n)
	}
	return fallback
}

// Search returns one page of the matching songs, or of the whole catalog when
// query is blank.
func (c *RhythmVerse) Search(ctx context.Context, query string, page, records int, system model.RhythmVerseSystem, filters *model.SearchFilters, sort model.SortKey, dir model.SortDir) (model.SearchResponse, error) {
	var body form
	endpoint := "list"
	if songid.Trim(query) != "" {
		endpoint = "search/live"
		body.add("text", query)
	}
	body.add("data_type", "full")
	body.add("records", strconv.Itoa(records))
	body.add("page", strconv.Itoa(page))
	body.addFilters(filters)
	body.addSort(sort, dir)

	path := string(cmp.Or(system, model.SystemCH)) + "/songfiles/" + endpoint
	data, raw, err := c.songFiles(ctx, path, body, 0)
	if err != nil {
		return model.SearchResponse{}, err
	}
	songs := make([]model.SongResult, 0, len(raw))
	for _, entry := range raw {
		// The format of this very file decides, not those of the song's other
		// versions.
		if song := c.song(asObject(entry)); !isPS3(song.GameFormat) {
			songs = append(songs, song)
		}
	}
	return model.SearchResponse{
		Songs:         songs,
		TotalFiltered: totalFiltered(data, len(songs)),
		Page:          page,
		Records:       records,
	}, nil
}

// CatalogPage returns a page of the whole catalog, most recently changed first.
func (c *RhythmVerse) CatalogPage(ctx context.Context, page int) (model.CatalogPage, error) {
	var body form
	body.add("data_type", "full")
	body.add("records", strconv.Itoa(RVCatalogRecords))
	body.add("page", strconv.Itoa(page))
	body.addSort(model.SortNewest, model.SortDesc)

	data, raw, err := c.songFiles(ctx, "all/songfiles/list", body, rvCatalogTimeout)
	if err != nil {
		return model.CatalogPage{}, err
	}
	items := make([]model.CatalogItem, 0, len(raw))
	seen := map[string]bool{}
	for _, entry := range raw {
		file := asObject(asObject(entry).get("file"))
		song := c.song(asObject(entry))
		if isPS3(song.GameFormat) {
			continue
		}
		uid := textOr(file.get("file_id"), song.Key)
		if uid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		items = append(items, model.CatalogItem{
			UID:        uid,
			ModifiedMs: rvDate(file.get("update_date")),
			Song:       song,
		})
	}
	return model.CatalogPage{Items: items, Found: totalFiltered(data, len(items))}, nil
}

// rvDate reads "YYYY-MM-DD HH:MM:SS" as UTC: the server's zone is unknown and
// the time only orders the catalog. It returns 0 when there is no date.
func rvDate(v any) int64 {
	s, _ := v.(string)
	if strings.HasPrefix(s, "0000") {
		return 0
	}
	ms, _ := dateMillis(strings.Replace(s, " ", "T", 1) + "Z")
	return ms
}

var (
	absoluteURLRe = regexp.MustCompile(`^` + songid.FoldASCII("http") + songid.FoldASCII("s") + `?://`)
	marketRe      = regexp.MustCompile(songid.FoldASCII("marketplace") + `\.` + songid.FoldASCII("xbox") + `\.` + songid.FoldASCII("com") + `|` +
		songid.FoldASCII("xbox") + `\.` + songid.FoldASCII("com") + `[^\n\r\x{2028}\x{2029}]*` + songid.FoldASCII("offers"))
)

func (c *RhythmVerse) absolute(v any) *string {
	if !truthy(v) {
		return nil
	}
	u := text(v)
	if absoluteURLRe.MatchString(u) {
		return &u
	}
	if !strings.HasPrefix(u, "/") {
		u = "/" + u
	}
	return new(c.baseURL + u)
}

func tier(v any) *int {
	if v == nil {
		return nil
	}
	var n int
	if f, ok := v.(float64); ok {
		if f <= 0 {
			return nil
		}
		n = int(min(f, 6))
	} else if parsed, ok := leadingInt(text(v)); ok && parsed > 0 {
		n = min(parsed, 6)
	} else {
		return nil
	}
	return &n
}

// difficulties prefers the tiers of the file that gets downloaded, which the
// site reads from the chart, over the song's aggregate of all versions.
func difficulties(file, data object) model.InstrumentDifficulties {
	source := data
	for _, name := range []string{"diff_guitar", "diff_bass", "diff_drums", "diff_vocals", "diff_keys", "diff_prokeys", "diff_band"} {
		if file.get(name) != nil {
			source = file
			break
		}
	}
	return model.InstrumentDifficulties{
		Guitar:    tier(source.get("diff_guitar")),
		Bass:      tier(source.get("diff_bass")),
		Drums:     tier(source.get("diff_drums")),
		Vocals:    tier(source.get("diff_vocals")),
		Keys:      tier(source.get("diff_keys")),
		ProGuitar: tier(source.get("diff_proguitar")),
		ProBass:   tier(source.get("diff_probass")),
		ProKeys:   tier(source.get("diff_prokeys")),
		GuitarGHL: tier(source.get("diff_guitarghl")),
		BassGHL:   tier(source.get("diff_bassghl")),
		Band:      tier(source.get("diff_band")),
	}
}

// expertOnly reads file.difficulties ({instrument: {e,m,h,x,all}}), which is
// accurate where has_reductions is not. It is nil when nothing is charted.
func expertOnly(diffs any) *bool {
	instruments, ok := values(diffs)
	if !ok {
		return nil
	}
	charted, reduced := false, false
	for _, v := range instruments {
		has := func(level string) bool { return asObject(v).get(level) == 1.0 }
		lower := has("e") || has("m") || has("h")
		charted = charted || lower || has("x") || has("all")
		reduced = reduced || lower
	}
	if !charted {
		return nil
	}
	return new(!reduced)
}

var noLevelsRe = regexp.MustCompile(songid.FoldASCII("vocal") + `|^` + songid.FoldASCII("pro") + `|` +
	songid.FoldASCII("real") + `|` + songid.FoldASCII("band"))

// levels is the subset of "emhx" charted on the instruments Clone Hero plays by
// difficulty. "" means there is data but no such level, nil that it is unknown.
func levels(diffs any) *string {
	found := map[string]bool{}
	add := func(instrument string, v any) {
		if noLevelsRe.MatchString(instrument) {
			return
		}
		flags := asObject(v)
		for _, l := range []string{"e", "m", "h", "x"} {
			if flags.get("all") == 1.0 || flags.get(l) == 1.0 {
				found[l] = true
			}
		}
	}
	switch d := diffs.(type) {
	case object:
		for name, v := range d.fields {
			add(name, v)
		}
	case []any:
		for i, v := range d {
			add(strconv.Itoa(i), v)
		}
	default:
		return nil
	}
	return new(joinLevels(found))
}

func joinLevels(found map[string]bool) string {
	out := ""
	var outSb343 strings.Builder
	for _, l := range []string{"e", "m", "h", "x"} {
		if found[l] {
			outSb343.WriteString(l)
		}
	}
	out += outSb343.String()
	return out
}

func (c *RhythmVerse) song(entry object) model.SongResult {
	d := asObject(entry.get("data"))
	f := asObject(entry.get("file"))
	serialized, _ := d.get("gameformats").(string)
	formats := phpStrings(serialized)
	var first any
	if len(formats) > 0 {
		first = formats[0]
	}
	gameFormat := optionalText(firstTruthy(f.get("gameformat"), first))

	download := textOr(f.get("download_url"), "")
	noDownload := download == "" || songid.ToLower(download) == "none"
	// Store-only DLC cannot be downloaded.
	official := marketRe.MatchString(download+" "+textOr(f.get("external_url"), "")) ||
		noDownload || f.get("gamesource") == "rbdlc" || f.get("source") == "hmx"

	// The key of a song without any id spells out missing names as JavaScript
	// would, so that it matches the stored catalog.
	spelled := func(name string) string {
		if v, ok := d.fields[name]; ok {
			return text(v)
		}
		return "undefined"
	}
	year := optionalInt(coalesce(d.get("year"), f.get("file_year")))
	if year != nil && *year == 0 {
		year = nil
	}
	var size *int64
	if n, ok := number(f.get("size")); ok {
		size = new(int64(n))
	}
	// Raw, with any <color> tags: the UI renders them.
	charter := optionalText(f.get("charter"))
	if charter == nil {
		charter = optionalText(asObject(f.get("author")).get("name"))
	}

	song := model.SongResult{
		Key:             textOr(coalesce(f.get("file_id"), d.get("record_id"), d.get("song_id")), spelled("artist")+"-"+spelled("title")),
		FileID:          optionalInt(f.get("file_id")),
		SongID:          optionalInt(d.get("song_id")),
		Title:           textOr(coalesce(d.get("title"), f.get("file_title")), "Neznámý název"),
		Artist:          textOr(coalesce(d.get("artist"), f.get("file_artist")), "Neznámý umělec"),
		Album:           textOr(coalesce(d.get("album"), f.get("file_album")), ""),
		Year:            year,
		Genre:           textOr(coalesce(d.get("genre"), f.get("file_genre")), ""),
		LengthSeconds:   optionalNumber(coalesce(d.get("song_length"), f.get("file_song_length"))),
		AlbumArtURL:     c.absolute(firstTruthy(d.get("album_art"), f.get("album_art"))),
		Difficulties:    difficulties(f, d),
		ExpertOnly:      expertOnly(f.get("difficulties")),
		Levels:          levels(f.get("difficulties")),
		Charter:         charter,
		Source:          optionalText(firstTruthy(f.get("gamesource"), f.get("source"))),
		GameFormat:      gameFormat,
		GameFormats:     formats,
		Official:        official,
		DownloadPageURL: optionalText(f.get("download_page_url_full")),
		ExternalURL:     optionalText(f.get("external_url")),
		SizeBytes:       size,
		Downloads:       optionalInt(f.get("downloads")),
	}
	if gameFormat != nil {
		song.NeedsConversion = needsConversion(*gameFormat)
		if len(formats) == 0 {
			song.GameFormats = []string{*gameFormat}
		}
	}
	if !noDownload {
		song.DownloadURL = c.absolute(f.get("download_url"))
	}
	if song.DownloadPageURL == nil {
		song.DownloadPageURL = c.absolute(f.get("download_page_url"))
	}
	if ms := rvDate(f.get("update_date")); ms != 0 {
		song.UpdatedMs = &ms
	}
	return song
}

// options reads a dictionary group, which maps ids to labels.
func options(v any, label func(id, label string) string) []model.FilterOption {
	group := asObject(v)
	out := make([]model.FilterOption, 0, len(group.names))
	for _, id := range group.orderedNames() {
		name := text(group.get(id))
		if label != nil {
			name = label(id, name)
		}
		out = append(out, model.FilterOption{ID: id, Label: name})
	}
	return out
}

// plausibleYears drops uploaders' jokes and typos (1066, 2112) from a list of
// years or decades and sorts it newest first. The songs stay searchable.
func plausibleYears(list []model.FilterOption) []model.FilterOption {
	now := float64(time.Now().Year())
	year := func(o model.FilterOption) float64 {
		n, _ := number(o.ID)
		return n
	}
	list = slices.DeleteFunc(list, func(o model.FilterOption) bool {
		y := year(o)
		return y < 1900 || y > now
	})
	slices.SortStableFunc(list, func(a, b model.FilterOption) int { return cmp.Compare(year(b), year(a)) })
	return list
}

// FilterOptions returns the choices of the advanced search. Genres, decades,
// years and lengths come from the site; instruments and difficulties are fixed.
func (c *RhythmVerse) FilterOptions(ctx context.Context, system model.RhythmVerseSystem) (model.FilterOptions, error) {
	res, err := send(ctx, request{
		url:     c.baseURL + "/api/" + string(cmp.Or(system, model.SystemCH)) + "/dictionary/list",
		headers: rvHeaders(),
	})
	if err != nil {
		return model.FilterOptions{}, err
	}
	if !res.ok() {
		return model.FilterOptions{}, fmt.Errorf("RhythmVerse dictionary vrátilo HTTP %d", res.status)
	}
	doc, err := res.json()
	if err != nil {
		return model.FilterOptions{}, fmt.Errorf("RhythmVerse dictionary: %w", err)
	}
	f := asObject(asObject(asObject(doc).get("data")).get("filters"))

	genre := options(f.get("genre"), nil)
	collator := collate.New(language.English)
	slices.SortStableFunc(genre, func(a, b model.FilterOption) int { return collator.CompareString(a.Label, b.Label) })
	return model.FilterOptions{
		Genre: genre,
		Instrument: []model.FilterOption{
			{ID: "guitar", Label: "Guitar"},
			{ID: "bass", Label: "Bass"},
			{ID: "drums", Label: "Drums"},
			{ID: "vocals", Label: "Vocals"},
			{ID: "keys", Label: "Keys"},
		},
		Difficulty: []model.FilterOption{
			{ID: "expert", Label: "Expert"},
			{ID: "hard", Label: "Hard"},
			{ID: "medium", Label: "Medium"},
			{ID: "easy", Label: "Easy"},
		},
		Decade:     plausibleYears(options(f.get("decade"), func(id, _ string) string { return id + "s" })),
		Year:       plausibleYears(options(f.get("year"), nil)),
		SongLength: options(f.get("song_length"), nil),
	}, nil
}
