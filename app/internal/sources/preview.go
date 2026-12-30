package sources

import (
	"context"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// Listening to a chart before downloading it is served by a 30 s clip of the
// official recording, matched by artist and title on iTunes, then Deezer.

const (
	itunesURL = "https://itunes.apple.com"
	deezerURL = "https://api.deezer.com"

	lookupTimeout = 8 * time.Second
	clipTimeout   = 12 * time.Second
	maxLookups    = 300
)

type clip struct {
	url    string
	artist string
	title  string
	source model.PreviewSource
}

// Previewer finds and downloads preview clips. It is safe for concurrent use.
type Previewer struct {
	userAgent string
	itunesURL string
	deezerURL string

	mu sync.Mutex
	// lookups remembers matches, and nil for songs without one. The UI caches
	// the audio itself. order holds its keys, oldest first.
	lookups map[string]*clip
	order   []string
}

// NewPreviewer returns a previewer that identifies itself with the app version
// and uses the services at the given URLs; an empty URL means the public one.
func NewPreviewer(version, itunes, deezer string) *Previewer {
	return &Previewer{
		userAgent: "ChartStudio/" + version,
		itunesURL: orDefault(itunes, itunesURL),
		deezerURL: orDefault(deezer, deezerURL),
		lookups:   map[string]*clip{},
	}
}

var spacesRe = regexp.MustCompile(`[` + songid.SpaceClass + `]+`)

func cleanTerm(s string) string {
	return songid.Trim(spacesRe.ReplaceAllString(songid.StripRichTags(s), " "))
}

// fold spells alternatives of lowercase words so they match in any ASCII case.
func fold(words ...string) string {
	for i, w := range words {
		words[i] = songid.FoldASCII(w)
	}
	return strings.Join(words, "|")
}

var (
	space = `[` + songid.SpaceClass + `]`

	featRe    = regexp.MustCompile(`[(\[]` + space + `*(?:` + fold("feat", "ft", "with") + `)[^)\]]*[)\]]`)
	editionRe = regexp.MustCompile(`\b(?:` + fold("remaster") + `(?:` + fold("ed") + `)?|` +
		fold("deluxe", "bonus track", "album version", "single version", "radio edit", "explicit", "clean") + `)\b`)
	remasterTailRe = regexp.MustCompile(space + `*[-–]` + space + `*(?:\d{4}` + space + `*)?` +
		fold("remaster") + `(?:` + fold("ed") + `)?[^\n\r\x{2028}\x{2029}]*$`)

	// Imitations pass for the original and are useless for recognizing a song.
	imitationRe = regexp.MustCompile(`\b(?:` +
		fold("karaoke", "tribute", "made famous by", "in the style of", "instrumental version", "cover version") + `|8(?:-|` + space + `)?` +
		fold("bit") + `|` + fold("lullaby ") + `(?:` + fold("version", "rendition") + `)|` + fold("piano tribute", "string quartet") + `)\b`)
)

// stripVersionNoise removes suffixes that do not change which song it is.
func stripVersionNoise(s string) string {
	for _, re := range []*regexp.Regexp{featRe, editionRe, remasterTailRe} {
		s = re.ReplaceAllString(s, " ")
	}
	return s
}

// score rates how well a candidate matches the requested song; -1 is unusable.
// The artist has to match: otherwise a catalog lacking the song answers with a
// namesake by someone else.
func score(artist, title string, candidate clip) int {
	if imitationRe.MatchString(candidate.title) && !imitationRe.MatchString(title) ||
		imitationRe.MatchString(candidate.artist) && !imitationRe.MatchString(artist) {
		return -1
	}
	ra, rt := songid.NormText(artist), songid.NormText(stripVersionNoise(title))
	ca, ct := songid.NormText(candidate.artist), songid.NormText(stripVersionNoise(candidate.title))
	if ra == "" || rt == "" || ca == "" || ct == "" {
		return -1
	}
	// Containment covers "feat." and punctuation, but two letters would be
	// found in almost any name.
	if ca != ra && (len(utf16.Encode([]rune(ra))) < 3 || !strings.Contains(ca, ra) && !strings.Contains(ra, ca)) {
		return -1
	}
	switch {
	case ct == rt:
		return 3
	case strings.Contains(ct, rt) || strings.Contains(rt, ct):
		return 2
	}
	return -1
}

func pickBest(artist, title string, candidates []clip) *clip {
	var best *clip
	bestScore := 0
	for _, c := range candidates {
		if s := score(artist, title, c); s > bestScore {
			bestScore, best = s, &c
		}
	}
	return best
}

// searchJSON fetches a search result, or nil when the service fails.
func (p *Previewer) searchJSON(ctx context.Context, address string) object {
	res, err := send(ctx, request{url: address, headers: map[string]string{"User-Agent": p.userAgent}, timeout: lookupTimeout})
	var doc any
	if err == nil && res.ok() {
		doc, err = res.json()
	}
	if err != nil || !res.ok() {
		slog.WarnContext(ctx, "preview: search failed", "url", address, "status", res.status, "error", err)
	}
	return asObject(doc)
}

func searchTerm(artist, title string) string {
	return url.QueryEscape(songid.Trim(artist + " " + title))
}

func (p *Previewer) lookupITunes(ctx context.Context, artist, title string) *clip {
	// The right version is often not first, behind more popular namesakes.
	res := p.searchJSON(ctx, p.itunesURL+"/search?term="+searchTerm(artist, title)+"&media=music&entity=song&limit=15")
	results, _ := res.get("results").([]any)
	var candidates []clip
	for _, raw := range results {
		r := asObject(raw)
		if u, ok := r.get("previewUrl").(string); ok && u != "" {
			a, _ := r.get("artistName").(string)
			t, _ := r.get("trackName").(string)
			candidates = append(candidates, clip{u, a, t, model.PreviewITunes})
		}
	}
	return pickBest(artist, title, candidates)
}

func (p *Previewer) lookupDeezer(ctx context.Context, artist, title string) *clip {
	res := p.searchJSON(ctx, p.deezerURL+"/search?q="+searchTerm(artist, title)+"&limit=15")
	results, _ := res.get("data").([]any)
	var candidates []clip
	for _, raw := range results {
		r := asObject(raw)
		if u, ok := r.get("preview").(string); ok && u != "" {
			a, _ := asObject(r.get("artist")).get("name").(string)
			t, _ := r.get("title").(string)
			candidates = append(candidates, clip{u, a, t, model.PreviewDeezer})
		}
	}
	return pickBest(artist, title, candidates)
}

func (p *Previewer) lookup(ctx context.Context, artist, title string) *clip {
	key := songid.Trim(songid.ToLower(artist + "\x00" + title))
	p.mu.Lock()
	hit, ok := p.lookups[key]
	p.mu.Unlock()
	if ok {
		return hit
	}

	hit = p.lookupITunes(ctx, artist, title)
	if hit == nil {
		hit = p.lookupDeezer(ctx, artist, title)
	}
	// An abandoned request says nothing about the song.
	if ctx.Err() != nil {
		return hit
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.lookups[key]; !ok {
		if len(p.order) >= maxLookups {
			delete(p.lookups, p.order[0])
			p.order = slices.Delete(p.order, 0, 1)
		}
		p.order = append(p.order, key)
	}
	p.lookups[key] = hit
	return hit
}

// Preview finds and downloads a clip of the song.
func (p *Previewer) Preview(ctx context.Context, artist, title string) model.PreviewResult {
	artist, title = cleanTerm(artist), cleanTerm(title)
	if artist == "" && title == "" {
		return model.PreviewResult{Reason: model.PreviewNotFound}
	}
	hit := p.lookup(ctx, artist, title)
	if hit == nil {
		return model.PreviewResult{Reason: model.PreviewNotFound}
	}
	res, err := send(ctx, request{url: hit.url, timeout: clipTimeout})
	if err != nil || !res.ok() {
		slog.WarnContext(ctx, "preview: clip download failed", "url", hit.url, "status", res.status, "error", err)
		return model.PreviewResult{Reason: model.PreviewError}
	}
	mime := strings.Join(res.header.Values("Content-Type"), ", ")
	if mime == "" {
		mime = "audio/mp4"
		if hit.source == model.PreviewDeezer {
			mime = "audio/mpeg"
		}
	}
	return model.PreviewResult{
		OK:            true,
		Mime:          mime,
		Data:          res.body,
		MatchedArtist: hit.artist,
		MatchedTitle:  hit.title,
		Source:        hit.source,
	}
}
