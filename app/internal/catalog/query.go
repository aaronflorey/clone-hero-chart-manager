package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	jsonv2 "encoding/json/v2"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// errNotReady is returned while the queried source has not been built yet.
var errNotReady = errors.New("Catalog is not ready yet")

// songLengths maps the song length filter ids to seconds, the upper bound being
// exclusive and 0 meaning none.
var songLengths = map[string][2]int{
	"short_range":     {0, 180},
	"medium_range":    {180, 300},
	"long_range":      {300, 420},
	"extralong_range": {420, 600},
	"epic_range":      {600, 0},
}

// instruments are the filterable instruments, in the order a tier range
// without a chosen instrument checks them.
var instruments = []struct{ id, column string }{
	{"guitar", "d_guitar"},
	{"bass", "d_bass"},
	{"drums", "d_drums"},
	{"vocals", "d_vocals"},
	{"keys", "d_keys"},
}

// manualHosts are links that cannot be downloaded without the user.
var manualHosts = []string{
	"mega.nz", "mega.co.nz", "mega.io", "mediafire.com", "bit.ly", "tinyurl.com", "t.co",
	"goo.gl", "ow.ly", "buff.ly", "is.gd", "v.gd", "cutt.ly", "shorturl.at", "rb.gy",
}

var (
	spaceRunRe = regexp.MustCompile(`[` + songid.SpaceClass + `]+`)
	integerRe  = regexp.MustCompile(`^[+-]?[0-9]+`)
)

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// likeContains is a LIKE pattern, with \ as escape, matching texts that contain s.
func likeContains(s string) string {
	return "%" + likeEscaper.Replace(s) + "%"
}

// leadingInt reads the integer a string starts with, as the UI does.
func leadingInt(s string) (float64, bool) {
	digits := integerRe.FindString(songid.Trim(s))
	n, err := strconv.ParseFloat(digits, 64)
	return n, err == nil && !math.IsInf(n, 0)
}

// filter collects the conditions of a query and their arguments.
type filter struct {
	conds []string
	args  []any
}

func (f *filter) add(cond string, args ...any) {
	f.conds = append(f.conds, cond)
	f.args = append(f.args, args...)
}

// addAny adds the alternatives as one condition, unless there are none.
func (f *filter) addAny(conds []string) {
	if len(conds) > 0 {
		f.conds = append(f.conds, "("+strings.Join(conds, " OR ")+")")
	}
}

func (f *filter) where() string {
	if len(f.conds) == 0 {
		return ""
	}
	return "WHERE " + strings.Join(f.conds, " AND ")
}

// buildFilter takes the owned song keys as a JSON array and whether the file
// has its indexes.
func buildFilter(q model.CatalogQuery, owned string, indexed bool) filter {
	var f filter
	switch q.Database {
	case model.DatabaseRhythmVerse:
		f.add(`src = 'rv'`)
	case model.DatabaseEnchor:
		f.add(`src = 'en'`)
	}
	// Encore is Clone Hero only, so the system restricts RhythmVerse rows.
	if q.System == model.SystemRB3 {
		f.add(`(src != 'rv' OR gameformat LIKE 'rb3%')`)
	} else if q.System != model.SystemAll {
		f.add(`(src != 'rv' OR gameformat = ?)`, string(q.System))
	}
	f.addText(q)
	f.addSongFields(q)
	f.addNames(q)

	// Unknown levels never match; rows without them fall back to expert_only.
	if q.Reductions == model.ReductionsExpert {
		f.add(`(levels = 'x' OR (levels IS NULL AND expert_only = 1))`)
	}
	for _, l := range q.Levels {
		if l == "e" || l == "m" || l == "h" || l == "x" {
			f.add(`instr(levels, ?) > 0`, l)
		}
	}
	if q.ExcludeOwned {
		f.add(`norm_key NOT IN (SELECT value FROM json_each(?))`, owned)
	}
	if q.UpdatedFrom != nil {
		f.add(`modified >= ?`, *q.UpdatedFrom)
	}
	if q.UpdatedTo != nil {
		f.add(`modified <= ?`, *q.UpdatedTo)
	}
	if q.DirectOnly {
		f.addDirectOnly()
	}
	f.addTiers(q)

	// The same chart in both databases is one row: Encore wins, except when
	// sorting by downloads, which only RhythmVerse has. Within a source the
	// newest row wins. Probing per row lets the page come out of the sort index
	// without grouping the whole catalog. Without the index of the probe each
	// one would scan the table, so then the winners are ranked in one pass.
	if q.Database == model.DatabaseBoth {
		preferred := SourceEN
		if q.Sort == model.SortDownloads {
			preferred = SourceRV
		}
		if indexed {
			f.add(`NOT EXISTS (SELECT 1 FROM charts c2 WHERE c2.merge_key = charts.merge_key AND (
  (c2.src != charts.src AND c2.src = '` + string(preferred) + `') OR
  (c2.src = charts.src AND (c2.modified > charts.modified OR (c2.modified = charts.modified AND c2.rowid > charts.rowid)))
))`)
		} else {
			f.add(`rowid IN (SELECT id FROM (SELECT rowid AS id, row_number() OVER (
  PARTITION BY merge_key ORDER BY src = '` + string(preferred) + `' DESC, modified DESC, rowid DESC
) AS place FROM charts) WHERE place = 1)`)
		}
	}
	return f
}

// addText requires every word of the text in the title, artist or album.
func (f *filter) addText(q model.CatalogQuery) {
	text := songid.Trim(q.Text)
	if text == "" {
		return
	}
	for _, term := range spaceRunRe.Split(text, -1) {
		arg := likeContains(term)
		f.add(`(title LIKE ? ESCAPE '\' OR artist LIKE ? ESCAPE '\' OR album LIKE ? ESCAPE '\')`, arg, arg, arg)
	}
}

// addSongFields filters by genre, year, decade and length.
func (f *filter) addSongFields(q model.CatalogQuery) {
	// Encore genres are free text, so a genre matches every genre containing it.
	var genres []string
	for _, g := range q.GenreLabels {
		if g = songid.Trim(g); g != "" {
			genres = append(genres, `genre LIKE ? ESCAPE '\'`)
			f.args = append(f.args, likeContains(g))
		}
	}
	f.addAny(genres)

	var years []any
	for _, y := range q.Year {
		if n, ok := leadingInt(y); ok {
			years = append(years, n)
		}
	}
	if len(years) > 0 {
		f.add(`year IN (`+strings.TrimSuffix(strings.Repeat("?,", len(years)), ",")+`)`, years...)
	}

	var decades []string
	for _, d := range q.Decade {
		if start, ok := leadingInt(d); ok {
			decades = append(decades, `(year BETWEEN ? AND ?)`)
			f.args = append(f.args, start, start+9)
		}
	}
	f.addAny(decades)

	var lengths []string
	for _, id := range q.SongLength {
		r, ok := songLengths[id]
		switch {
		case !ok:
		case r[1] == 0:
			lengths = append(lengths, `(length_s >= ?)`)
			f.args = append(f.args, r[0])
		default:
			lengths = append(lengths, `(length_s >= ? AND length_s < ?)`)
			f.args = append(f.args, r[0], r[1])
		}
	}
	f.addAny(lengths)
}

// artistWordsSQL is songid.ArtistWords of the artist column, without the outer
// spaces.
var artistWordsSQL = func() string {
	expr := "lower(artist)"
	for _, sep := range songid.ArtistSeparators {
		expr = "replace(" + expr + ", '" + strings.ReplaceAll(sep, "'", "''") + "', ' ')"
	}
	return "replace(replace(" + expr + ", '  ', ' '), '  ', ' ')"
}()

// addNames filters by artist, charter and album.
func (f *filter) addNames(q model.CatalogQuery) {
	if artist := songid.Trim(q.Artist); artist != "" {
		// A whole word or phrase of the artist field.
		words := songid.ArtistWords(artist)
		// The longest word, which a matching artist field contains as it is,
		// spares most rows the costly splitting into words.
		longest := ""
		for _, w := range strings.Fields(words) {
			if len(w) > len(longest) {
				longest = w
			}
		}
		f.add(`(artist = ? OR artist LIKE ? ESCAPE '\' AND (' ' || `+artistWordsSQL+` || ' ') LIKE ? ESCAPE '\')`,
			artist, likeContains(longest), likeContains(words))
	}
	if charter := songid.Trim(q.Charter); charter != "" {
		f.add(`charter_plain LIKE ? ESCAPE '\'`, likeContains(charter))
	}
	if album := songid.Trim(q.Album); album != "" {
		f.add(`album LIKE ? ESCAPE '\'`, likeContains(album))
	}
}

// addDirectOnly keeps what downloads with one click: no store-only charts and
// no hosts or link shorteners that need the user.
func (f *filter) addDirectOnly() {
	const link = `COALESCE(NULLIF(download_url, ''), NULLIF(download_page_url, ''))`
	f.add(`official = 0`)
	f.add(link + ` IS NOT NULL`)
	for _, h := range []string{"mega", "mediafire"} {
		f.add(`COALESCE(host, '') NOT LIKE '%` + h + `%'`)
	}
	for _, h := range manualHosts {
		f.add(link + ` NOT LIKE '%` + h + `%'`)
	}
}

// addTiers requires the chosen instruments to be charted within the tier range,
// or, with no instrument chosen and a narrowed range, any of them.
func (f *filter) addTiers(q model.CatalogQuery) {
	low, high := 0, 6
	if q.DiffMin != nil {
		low = *q.DiffMin
	}
	if q.DiffMax != nil {
		high = *q.DiffMax
	}
	chosen := false
	for _, id := range q.Instruments {
		i := slices.IndexFunc(instruments, func(in struct{ id, column string }) bool { return in.id == id })
		if i < 0 {
			continue
		}
		chosen = true
		col := instruments[i].column
		f.add(col+` IS NOT NULL AND `+col+` BETWEEN ? AND ?`, low, high)
	}
	if chosen || (low <= 0 && high >= 6) {
		return
	}
	var ranges []string
	for _, in := range instruments {
		ranges = append(ranges, `(`+in.column+` IS NOT NULL AND `+in.column+` BETWEEN ? AND ?)`)
		f.args = append(f.args, low, high)
	}
	f.addAny(ranges)
}

// orderBy puts rows without the sorted value last. Unless byIndex, sorting by
// length or downloads scans and sorts rather than walking the index of that
// order.
func orderBy(sort model.SortKey, dir model.SortDir, byIndex bool) string {
	// A unary plus keeps SQLite from using an index for the term.
	noIndex := ""
	if !byIndex {
		noIndex = "+"
	}
	if sort == "" {
		sort = model.SortRelevance
	}
	if dir == "" {
		dir = model.SortDefaultDir[sort]
	}
	d := "DESC"
	if dir == model.SortAsc {
		d = "ASC"
	}
	switch sort {
	case model.SortTitle:
		return "ORDER BY title " + d + ", artist ASC"
	case model.SortArtist:
		return "ORDER BY artist " + d + ", title ASC"
	case model.SortLength:
		return "ORDER BY " + noIndex + "length_s IS NULL, length_s " + d + ", artist ASC"
	case model.SortDownloads:
		return "ORDER BY " + noIndex + "downloads IS NULL, downloads " + d + ", artist ASC"
	case model.SortRelevance:
		// Without a choice of the user, the newest come first.
		return "ORDER BY modified DESC, artist ASC"
	default:
		return "ORDER BY modified " + d + ", artist ASC"
	}
}

// ready reports whether the sources a database needs have been built.
func ready(ctx context.Context, db *sql.DB, database model.Database) bool {
	keys, count := []any{"full_done:rv", "full_done:en"}, 2
	switch database {
	case model.DatabaseEnchor:
		keys, count = []any{"full_done:en", "full_done:en"}, 1
	case model.DatabaseRhythmVerse:
		keys, count = []any{"full_done:rv", "full_done:rv"}, 1
	}
	var done bool
	// A catalog that cannot be read is as unusable as an unbuilt one.
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) = ? FROM meta WHERE key IN (?, ?) AND value = '1'`,
		count, keys[0], keys[1]).Scan(&done)
	if err != nil && ctx.Err() == nil {
		slog.Warn("catalog readiness check failed", "error", err)
	}
	return done
}

// Query returns one page of the charts matching q.
func (c *Catalog) Query(ctx context.Context, q model.CatalogQuery) (model.SearchResponse, error) {
	var res model.SearchResponse
	db, err := c.reader()
	if err != nil || !ready(ctx, db, q.Database) {
		return res, errNotReady
	}
	f := buildFilter(q, c.ownedKeys(), c.isIndexed())
	where := f.where()

	total, err := c.count(ctx, db, where, f.args)
	if err != nil {
		return res, fmt.Errorf("count catalog matches: %w", err)
	}
	page, records := max(1, q.Page), max(1, q.Records)
	// Walking a sort index reads rows until the page is full, which for a page
	// reaching past half of the matches is slower than sorting just those.
	order := orderBy(q.Sort, q.SortDir, float64(page)*float64(records) <= float64(total)/2)
	// Within a date range, rows equal in length or downloads are listed oldest
	// first across both databases, also when they come out of the sort index.
	if q.Database == model.DatabaseBoth && (q.UpdatedFrom != nil || q.UpdatedTo != nil) &&
		(q.Sort == model.SortLength || q.Sort == model.SortDownloads) {
		order += ", modified"
	}
	// Bound as integers, the limit makes SQLite drop the sort index for some
	// filters, which takes a thousand times longer for a page.
	args := append(f.args, float64(records), float64(page-1)*float64(records))
	songs, err := selectSongs(ctx, db, where+" "+order+" LIMIT ? OFFSET ?", args)
	if err != nil {
		return res, fmt.Errorf("query catalog: %w", err)
	}
	return model.SearchResponse{Songs: songs, TotalFiltered: total, ResultCount: &total, Page: page, Records: records}, nil
}

// count counts the matches of a filter. Counting scans them all and the result
// only changes with the data, so it is cached.
func (c *Catalog) count(ctx context.Context, db *sql.DB, where string, args []any) (int, error) {
	key := fmt.Sprintf("%s\x00%#v", where, args)
	c.cacheMu.Lock()
	n, ok := c.counts[key]
	generation := c.generation
	c.cacheMu.Unlock()
	if ok {
		return n, nil
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM charts `+where, args...).Scan(&n); err != nil {
		return 0, err
	}
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if generation == c.generation {
		if len(c.counts) > 200 {
			clear(c.counts)
		}
		c.counts[key] = n
	}
	return n, nil
}

const songColumns = `key, file_id, song_id, title, artist, album, genre, year, length_s, art,
  d_guitar, d_bass, d_drums, d_vocals, d_keys, d_proguitar, d_probass,
  d_prokeys, d_guitarghl, d_bassghl, d_band,
  expert_only, levels, charter, host, gameformat, gameformats,
  needs_conversion, official, download_url, download_page_url, external_url,
  drive_folder_url, size_bytes, downloads, modified`

func selectSongs(ctx context.Context, db *sql.DB, tail string, args []any) ([]model.SongResult, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+songColumns+` FROM charts `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var songs []model.SongResult
	for rows.Next() {
		song, err := scanSong(rows)
		if err != nil {
			return nil, err
		}
		songs = append(songs, song)
	}
	return songs, rows.Err()
}

func scanSong(rows *sql.Rows) (model.SongResult, error) {
	var (
		s                                             model.SongResult
		fileID, songID, year, size, downloads, expert sql.Null[float64]
		tiers                                         [11]sql.Null[float64]
		formats                                       string
		needsConversion, official                     int
		modified                                      float64
	)
	dest := []any{&s.Key, &fileID, &songID, &s.Title, &s.Artist, &s.Album, &s.Genre, &year, &s.LengthSeconds, &s.AlbumArtURL}
	for i := range tiers {
		dest = append(dest, &tiers[i])
	}
	dest = append(dest, &expert, &s.Levels, &s.Charter, &s.Source, &s.GameFormat, &formats,
		&needsConversion, &official, &s.DownloadURL, &s.DownloadPageURL, &s.ExternalURL,
		&s.DriveFolderURL, &size, &downloads, &modified)
	if err := rows.Scan(dest...); err != nil {
		return s, err
	}
	if err := jsonv2.Unmarshal([]byte(formats), &s.GameFormats); err != nil {
		return s, fmt.Errorf("game formats of %q: %w", s.Key, err)
	}
	s.FileID, s.SongID, s.Year, s.Downloads = intPtr(fileID), intPtr(songID), intPtr(year), intPtr(downloads)
	d := &s.Difficulties
	for i, field := range []**int{&d.Guitar, &d.Bass, &d.Drums, &d.Vocals, &d.Keys, &d.ProGuitar, &d.ProBass, &d.ProKeys, &d.GuitarGHL, &d.BassGHL, &d.Band} {
		*field = intPtr(tiers[i])
	}
	if expert.Valid {
		b := expert.V == 1
		s.ExpertOnly = &b
	}
	if size.Valid {
		n := int64(size.V)
		s.SizeBytes = &n
	}
	s.NeedsConversion, s.Official = needsConversion == 1, official == 1
	if modified != 0 {
		ms := int64(modified)
		s.UpdatedMs = &ms
	}
	return s, nil
}
