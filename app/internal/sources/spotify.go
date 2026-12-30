package sources

import (
	"context"
	"log/slog"
	"net/url"
	"regexp"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// Public playlists are read through a Cloudflare worker (see worker/) that
// pages through the official API, or else from the embed page, which needs no
// key but stops at about 100 tracks.

const (
	spotifyWorkerURL = "https://chm-spotify.hoskovskyjan.workers.dev"
	spotifyEmbedURL  = "https://open.spotify.com"
	spotifyUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0 Safari/537.36"

	// An embed with exactly this many tracks was probably cut.
	embedCap            = 100
	defaultPlaylistName = "Spotify playlist"
)

// Spotify resolves Spotify playlist links.
type Spotify struct {
	workerURL string
	embedURL  string
}

// NewSpotify returns a resolver using the worker and embed pages at the given
// URLs; an empty URL means the public one.
func NewSpotify(workerURL, embedURL string) *Spotify {
	return &Spotify{workerURL: orDefault(workerURL, spotifyWorkerURL), embedURL: orDefault(embedURL, spotifyEmbedURL)}
}

var (
	spotifyURIRe  = regexp.MustCompile(`spotify:playlist:([A-Za-z0-9]+)`)
	spotifyLinkRe = regexp.MustCompile(songid.FoldASCII("open") + `\.` + songid.FoldASCII("spotify") + `\.` + songid.FoldASCII("com") +
		`/(?:` + songid.FoldASCII("intl") + `-[a-zA-Z-]+/)?` + songid.FoldASCII("playlist") + `/([A-Za-z0-9]+)`)
	spotifyIDRe = regexp.MustCompile(`^[A-Za-z0-9]{22}$`)
	nextDataRe  = regexp.MustCompile(`<script id="__NEXT_DATA__"[^>]*>((?s:.*?))</script>`)
)

// playlistID accepts a playlist link, a spotify:playlist: URI or a bare id.
func playlistID(input string) string {
	s := songid.Trim(input)
	for _, re := range []*regexp.Regexp{spotifyURIRe, spotifyLinkRe} {
		if m := re.FindStringSubmatch(s); m != nil {
			return m[1]
		}
	}
	if spotifyIDRe.MatchString(s) {
		return s
	}
	return ""
}

func playlistFailure(reason model.PlaylistResolveError) model.PlaylistResolveResult {
	return model.PlaylistResolveResult{Error: reason}
}

func playlist(name any, tracks []model.PlaylistTrack, truncated bool) model.PlaylistResolveResult {
	title, _ := name.(string)
	if title = songid.Trim(title); title == "" {
		title = defaultPlaylistName
	}
	return model.PlaylistResolveResult{
		OK:        true,
		Source:    model.PlaylistSpotify,
		Name:      &title,
		Tracks:    tracks,
		Truncated: &truncated,
	}
}

// playlistTracks keeps the entries that have both a title and an artist.
func playlistTracks(list []any, artistField, durationField string) []model.PlaylistTrack {
	var tracks []model.PlaylistTrack
	for _, raw := range list {
		entry := asObject(raw)
		title, _ := entry.get("title").(string)
		artist, _ := entry.get(artistField).(string)
		track := model.PlaylistTrack{Title: songid.Trim(title), Artist: songid.Trim(artist)}
		if ms, ok := entry.get(durationField).(float64); ok {
			track.DurationMs = new(int64(ms))
		}
		if track.Title != "" && track.Artist != "" {
			tracks = append(tracks, track)
		}
	}
	return tracks
}

// Resolve loads the tracks of the playlist that input links to.
func (s *Spotify) Resolve(ctx context.Context, input string) model.PlaylistResolveResult {
	id := playlistID(input)
	if id == "" {
		return playlistFailure(model.PlaylistNotAPlaylist)
	}
	if result, ok := s.viaWorker(ctx, id); ok {
		return result
	}
	return s.viaEmbed(ctx, id)
}

// viaWorker reports false on any failure. The embed page then gets a try, as it
// also shows the editorial playlists the official API refuses.
func (s *Spotify) viaWorker(ctx context.Context, id string) (model.PlaylistResolveResult, bool) {
	res, err := send(ctx, request{
		url:     s.workerURL + "/?url=" + url.QueryEscape(id),
		headers: map[string]string{"Accept": "application/json"},
	})
	if err != nil {
		slog.WarnContext(ctx, "spotify: worker unreachable, using the embed page", "playlist", id, "error", err)
		return model.PlaylistResolveResult{}, false
	}
	doc, err := res.json()
	data := asObject(doc)
	list, _ := data.get("tracks").([]any)
	tracks := playlistTracks(list, "artist", "durationMs")
	// 400 and 404 carry an answer; other failures are the worker's own.
	answered := res.ok() || res.status == 400 || res.status == 404
	if !answered || err != nil || data.get("ok") != true || len(tracks) == 0 {
		slog.WarnContext(ctx, "spotify: worker has no tracks, using the embed page",
			"playlist", id, "status", res.status, "reason", data.get("error"), "error", err)
		return model.PlaylistResolveResult{}, false
	}
	return playlist(data.get("name"), tracks, data.get("truncated") == true), true
}

func (s *Spotify) viaEmbed(ctx context.Context, id string) model.PlaylistResolveResult {
	res, err := send(ctx, request{
		url:     s.embedURL + "/embed/playlist/" + id,
		headers: map[string]string{"User-Agent": spotifyUserAgent, "Accept-Language": "en"},
	})
	fail := func(reason model.PlaylistResolveError) model.PlaylistResolveResult {
		slog.WarnContext(ctx, "spotify: embed page failed", "playlist", id, "reason", reason, "status", res.status, "error", err)
		return playlistFailure(reason)
	}
	switch {
	case err != nil:
		return fail(model.PlaylistNetwork)
	case res.status == 404:
		return fail(model.PlaylistNotFound)
	case !res.ok():
		return fail(model.PlaylistNetwork)
	}
	m := nextDataRe.FindSubmatch(res.body)
	if m == nil {
		return fail(model.PlaylistParse)
	}
	var data any
	if data, err = decodeJSON(m[1]); err != nil {
		return fail(model.PlaylistParse)
	}
	entity := playlistEntity(data)
	list, _ := entity.get("trackList").([]any)
	tracks := playlistTracks(list, "subtitle", "duration")
	if len(tracks) == 0 {
		return fail(model.PlaylistEmpty)
	}
	return playlist(entity.get("name"), tracks, len(tracks) >= embedCap)
}

// playlistEntity finds the object with a trackList in __NEXT_DATA__, whose
// layout has changed between versions.
func playlistEntity(data any) object {
	direct := data
	for _, name := range []string{"props", "pageProps", "state", "data", "entity"} {
		direct = asObject(direct).get(name)
	}
	if _, ok := asObject(direct).get("trackList").([]any); ok {
		return asObject(direct)
	}
	found, _ := findTrackList(data)
	return found
}

func findTrackList(v any) (object, bool) {
	if o := asObject(v); o.fields != nil {
		if _, ok := o.get("trackList").([]any); ok {
			return o, true
		}
	}
	children, _ := values(v)
	for _, child := range children {
		if found, ok := findTrackList(child); ok {
			return found, true
		}
	}
	return object{}, false
}
