package sources_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sources"
)

func serve(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRhythmVerseReadsLooselyTypedSongsAndHidesPS3(t *testing.T) {
	base := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"status":"success","data":{"records":{"total_filtered":"40"},"songs":[
			{"data":{"title":"One","gameformats":"a:1:{i:0;s:7:\"rb3xbox\";}","diff_guitar":6},
			 "file":{"file_id":"7","download_url":"/dl/7","diff_guitar":"9","diff_drums":0,"difficulties":[]}},
			{"data":{"title":"Shop"},"file":{"file_id":8,"download_url":"None"}},
			{"data":{"title":"Locked"},"file":{"gameformat":"rb3ps3"}}]}}`)
	})
	res, err := sources.NewRhythmVerse(base).Search(context.Background(), "one", 1, 25, "", nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Songs) != 2 || res.TotalFiltered != 40 {
		t.Fatalf("got %d songs of %d", len(res.Songs), res.TotalFiltered)
	}
	one, shop := res.Songs[0], res.Songs[1]
	if !one.NeedsConversion || one.DownloadURL == nil || *one.DownloadURL != base+"/dl/7" {
		t.Errorf("conversion %v, download %v", one.NeedsConversion, one.DownloadURL)
	}
	// The file's tiers win over the song's, capped at 6; 0 is not charted.
	if one.Difficulties.Guitar == nil || *one.Difficulties.Guitar != 6 || one.Difficulties.Drums != nil {
		t.Errorf("difficulties %+v", one.Difficulties)
	}
	// An empty PHP array is data without levels, not missing data.
	if one.Levels == nil || *one.Levels != "" || one.ExpertOnly != nil {
		t.Errorf("levels %v, expert only %v", one.Levels, one.ExpertOnly)
	}
	if !shop.Official || shop.DownloadURL != nil {
		t.Errorf("store song: official %v, download %v", shop.Official, shop.DownloadURL)
	}
}

func TestEnchorRetriesBusyServerOnly(t *testing.T) {
	for _, tc := range []struct {
		status, failures, requests int
		ok                         bool
	}{
		{503, 2, 3, true},
		{429, 3, 3, false},
		{400, 1, 1, false},
	} {
		var requests atomic.Int32
		base := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			if int(requests.Add(1)) <= tc.failures {
				w.WriteHeader(tc.status)
				return
			}
			io.WriteString(w, `{"found":9,"data":[{"chartId":1,"md5":"a"},{"chartId":1,"md5":"a"}]}`)
		})
		res, err := sources.NewEnchor(base, "").Search(context.Background(), "x", 1, 25, nil, "", "")
		if (err == nil) != tc.ok || int(requests.Load()) != tc.requests {
			t.Errorf("status %d: err %v after %d requests", tc.status, err, requests.Load())
		}
		if tc.ok && len(res.Songs) != 1 {
			t.Errorf("repeated chart not dropped: %d songs", len(res.Songs))
		}
	}
}

func TestSearchBoth(t *testing.T) {
	rvBody := `{"status":"success","data":{"records":{"total_filtered":100},"songs":[{"data":{"title":"R"},"file":{"file_id":1}}]}}`
	enBody := `{"found":30,"data":[{"chartId":2,"name":"E"}]}`
	for _, tc := range []struct {
		name           string
		rvDown, enDown bool
		filters        *model.SearchFilters
		titles         string
		total, count   int
		err            string
	}{
		{name: "merged, Encore first", titles: "E R", total: 100, count: 130},
		{name: "one database down", rvDown: true, titles: "E", total: 30, count: 30},
		{name: "both down", rvDown: true, enDown: true, err: "RhythmVerse API vrátilo HTTP 500"},
		{name: "filter only RhythmVerse knows", filters: &model.SearchFilters{Genre: []string{"rock"}}, titles: "R", total: 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := func(down bool, body string) string {
				return serve(t, func(w http.ResponseWriter, _ *http.Request) {
					if down {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					io.WriteString(w, body)
				})
			}
			res, err := sources.Search(context.Background(),
				sources.NewRhythmVerse(provider(tc.rvDown, rvBody)),
				sources.NewEnchor(provider(tc.enDown, enBody), ""),
				sources.Query{Page: 1, Records: 25, Database: model.DatabaseBoth, Filters: tc.filters})
			if tc.err != "" {
				if err == nil || err.Error() != tc.err {
					t.Fatalf("error %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var titles []string
			for _, s := range res.Songs {
				titles = append(titles, s.Title)
			}
			count := 0
			if res.ResultCount != nil {
				count = *res.ResultCount
			}
			if strings.Join(titles, " ") != tc.titles || res.TotalFiltered != tc.total || count != tc.count {
				t.Errorf("got %q, total %d, count %d", titles, res.TotalFiltered, count)
			}
		})
	}
}

func TestSpotifyFallsBackToTheEmbedPage(t *testing.T) {
	worker := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"ok":false,"error":"not-found"}`)
	})
	embed := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `<script id="__NEXT_DATA__" type="application/json">{"moved":[{"name":"Mine","trackList":[
			{"title":" One ","subtitle":"Metallica","duration":5},{"title":"No artist"}]}]}</script>`)
	})
	got := sources.NewSpotify(worker, embed).Resolve(context.Background(), "https://open.spotify.com/intl-cs/playlist/abc?si=1")
	if !got.OK || *got.Name != "Mine" || *got.Truncated || len(got.Tracks) != 1 || got.Tracks[0].Title != "One" {
		t.Errorf("got %+v", got)
	}
}

func TestPreviewMatchesArtistAndRemembersTheMatch(t *testing.T) {
	var searches []string
	var base string
	base = serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clip" {
			w.Header().Set("Content-Type", "audio/mp4")
			io.WriteString(w, r.URL.Query().Get("n"))
			return
		}
		searches = append(searches, r.URL.Path)
		var results []string
		for _, c := range [][3]string{
			{"other", "Someone Else", "Voices in My Head"},
			{"karaoke", "Falling in Reverse", "Voices in My Head (Karaoke Version)"},
			{"right", "Falling In Reverse", "Voices in My Head - 2011 Remaster"},
		} {
			results = append(results, `{"previewUrl":"`+base+`/clip?n=`+c[0]+`","artistName":"`+c[1]+`","trackName":"`+c[2]+`"}`)
		}
		io.WriteString(w, `{"results":[`+strings.Join(results, ",")+`]}`)
	})
	p := sources.NewPreviewer("1.0", base, base)
	for range 2 {
		got := p.Preview(context.Background(), "<color=#f00>Falling in Reverse</color>", "Voices in My Head")
		if !got.OK || string(got.Data) != "right" {
			t.Fatalf("got %+v", got)
		}
	}
	if !slices.Equal(searches, []string{"/search"}) {
		t.Errorf("searched %v", searches)
	}
}

func TestResponsesStartingWithAByteOrderMarkAreRead(t *testing.T) {
	base := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "\uFEFF"+`{"found":1,"data":[{"chartId":1,"name":"E"}]}`)
	})
	res, err := sources.NewEnchor(base, "").Search(context.Background(), "", 1, 25, nil, "", "")
	if err != nil || len(res.Songs) != 1 {
		t.Fatalf("got %d songs, error %v", len(res.Songs), err)
	}
}

func TestPreviewRemembersArtistAndTitleSeparately(t *testing.T) {
	var searches atomic.Int32
	base := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		searches.Add(1)
		io.WriteString(w, `{"results":[],"data":[]}`)
	})
	p := sources.NewPreviewer("1.0", base, base)
	p.Preview(context.Background(), "Black", "Sabbath Paranoid")
	p.Preview(context.Background(), "Black Sabbath", "Paranoid")
	// iTunes and Deezer for each song.
	if got := searches.Load(); got != 4 {
		t.Errorf("%d searches", got)
	}
}
