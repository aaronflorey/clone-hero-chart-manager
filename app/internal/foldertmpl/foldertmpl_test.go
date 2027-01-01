package foldertmpl_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"slices"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/foldertmpl"
)

// testdata/golden.json is what the UI's preview renders for these songs. A
// surrogate pair cut by truncation reads as U+FFFD, as on disk.
func TestRenderMatchesUI(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Song struct {
			Artist  string  `json:"artist"`
			Title   string  `json:"title"`
			Album   string  `json:"album"`
			Genre   string  `json:"genre"`
			Year    *int    `json:"year"`
			Charter *string `json:"charter"`
			Source  string  `json:"source"`
		} `json:"song"`
		Template string   `json:"template"`
		Dirs     []string `json:"dirs"`
		Name     string   `json:"name"`
		Preview  string   `json:"preview"`
	}
	if err := json.Unmarshal(raw, &cases, jsontext.AllowInvalidUTF8(true)); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		song := foldertmpl.Song{Artist: c.Song.Artist, Title: c.Song.Title, Album: c.Song.Album, Genre: c.Song.Genre, Year: c.Song.Year, Source: c.Song.Source}
		if c.Song.Charter != nil {
			song.Charter = *c.Song.Charter
		}
		got := foldertmpl.Render(song, c.Template)
		if !slices.Equal(got.Dirs, c.Dirs) || got.Name != c.Name {
			t.Errorf("Render(%q) of %q - %q = %q %q, want %q %q", c.Template, song.Artist, song.Title, got.Dirs, got.Name, c.Dirs, c.Name)
		}
		if p := foldertmpl.Preview(song, c.Template); p != c.Preview {
			t.Errorf("Preview(%q) = %q, want %q", c.Template, p, c.Preview)
		}
	}
}
