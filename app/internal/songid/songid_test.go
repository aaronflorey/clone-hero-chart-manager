package songid_test

import (
	"encoding/json/v2"
	"os"
	"slices"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// testdata/golden.json is what the UI's JavaScript computes for these names.
func TestMatchesUI(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Artist string `json:"artist"`
		Title  string `json:"title"`
		Norm   string `json:"norm"`
		Key    string `json:"key"`
		TwoX   bool   `json:"twoX"`
		Titled string `json:"titled"`
		Words  string `json:"words"`
		Strip  string `json:"strip"`
		Merge  string `json:"merge"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		check := func(name string, got, want any) {
			if got != want {
				t.Errorf("%s(%q, %q) = %q, want %q", name, c.Artist, c.Title, got, want)
			}
		}
		check("NormText", songid.NormText(c.Artist), c.Norm)
		check("SongKey", songid.SongKey(c.Artist, c.Title), c.Key)
		check("HasTwoX", songid.HasTwoX(c.Title), c.TwoX)
		check("TitleWithTwoX", songid.TitleWithTwoX(c.Artist, c.Title), c.Titled)
		check("ArtistWords", songid.ArtistWords(c.Artist), c.Words)
		check("StripRichTags", songid.StripRichTags(c.Artist), c.Strip)
		check("MergeKeyRaw", songid.MergeKeyRaw(c.Artist, c.Title, "", []*int{new(0), nil, new(6)}, nil), c.Merge)
	}
}

func TestMergeBoth(t *testing.T) {
	chart := func(key, artist string, guitar int) model.SongResult {
		return model.SongResult{Key: key, Artist: artist, Title: "One", Difficulties: model.InstrumentDifficulties{Guitar: &guitar}}
	}
	rv := []model.SongResult{chart("rv-same", "METALLICA ", 3), chart("rv-harder", "Metallica", 5)}
	encore := []model.SongResult{chart("en-same", "Metallica", 3)}

	for sort, want := range map[model.SortKey][]string{
		model.SortRelevance: {"en-same", "rv-harder"},
		model.SortDownloads: {"rv-same", "rv-harder"},
	} {
		var got []string
		for _, s := range songid.MergeBoth(rv, encore, sort) {
			got = append(got, s.Key)
		}
		if !slices.Equal(got, want) {
			t.Errorf("sort %s: got %v, want %v", sort, got, want)
		}
	}
}
