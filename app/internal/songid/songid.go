// Package songid derives the keys that identify a song by name. Everything that
// compares songs (library ownership, duplicates, merging the two databases)
// goes through it, and the UI computes the same keys, so the output must not
// change: keys are also stored in the catalog database.
package songid

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

var (
	// Clone Hero / Unity rich-text tags such as <color=#f00>.
	richTagRe = regexp.MustCompile(`</?(?:` + foldAll("color", "b", "i", "u", "s", "size", "material", "quad", "sprite", "alpha", "mark", "noparse") + `)\b[^>]*>`)

	// Bracketed 2x Bass Pedal markers such as "(2x Bass Pedal)" or "[2x]". Only
	// in brackets, so that titles like "12XU" do not count.
	twoXRe = regexp.MustCompile(space(`S*[(\[]S*2S*`) + FoldASCII("x") +
		space(`(?:S+(?:`) + FoldASCII("bass") + space(`(?:S+(?:`) + FoldASCII("pedal") + FoldASCII("s") + `?|` + FoldASCII("version") + `))?|` +
		FoldASCII("pedal") + FoldASCII("s") + `?|` + FoldASCII("kick") + `))?` +
		space(`(?:S+`) + FoldASCII("expert") + `\+?)?` + space(`S*[)\]]`))

	spaceRunRe = regexp.MustCompile(`[` + SpaceClass + `]+`)
)

// space expands every S in a pattern into JavaScript's \s.
func space(pattern string) string {
	return strings.ReplaceAll(pattern, "S", "["+SpaceClass+"]")
}

func foldAll(words ...string) string {
	for i, w := range words {
		words[i] = FoldASCII(w)
	}
	return strings.Join(words, "|")
}

// StripRichTags removes rich-text tags for display. The game renders them; the
// files keep them.
func StripRichTags(s string) string {
	return Trim(richTagRe.ReplaceAllString(s, ""))
}

// NormText reduces a text to its letters and digits, without tags, accents and
// case, so that different spellings of one name compare equal.
func NormText(s string) string {
	s = norm.NFD.String(richTagRe.ReplaceAllString(s, ""))
	s = strings.Map(func(r rune) rune {
		if r >= 0x300 && r <= 0x36f {
			return -1
		}
		return r
	}, s)
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, ToLower(s))
}

// HasTwoX reports whether a name marks a 2x Bass Pedal version.
func HasTwoX(s string) bool {
	return twoXRe.MatchString(s)
}

// TitleWithTwoX adds the 2x marker of the folder name to a title that lost it,
// which happens to song.ini when a Rock Band file is converted.
func TitleWithTwoX(title, folderName string) string {
	if !HasTwoX(title) && HasTwoX(folderName) {
		return title + " (2x)"
	}
	return title
}

// SongKey identifies a song regardless of chart version: "artist|title". A 2x
// Bass Pedal version is a different song, whatever way the marker is written.
func SongKey(artist, title string) string {
	suffix := ""
	if m := twoXRe.FindStringIndex(title); m != nil {
		title = title[:m[0]] + " " + title[m[1]:]
		suffix = "|2x"
	}
	return NormText(artist) + "|" + NormText(title) + suffix
}

// MergeTiers returns the tiers of a chart in the order MergeKeyRaw signs them,
// which is the catalog's column order.
func MergeTiers(d model.InstrumentDifficulties) []*int {
	return []*int{d.Guitar, d.Bass, d.Drums, d.Vocals, d.Keys, d.ProGuitar, d.ProBass, d.ProKeys, d.GuitarGHL, d.BassGHL, d.Band}
}

// MergeKeyRaw identifies one particular chart, to merge the two databases. The
// difficulty signature keeps different charts of one charter apart.
func MergeKeyRaw(artist, title, charter string, tiers []*int, expertOnly *bool) string {
	sig := make([]string, len(tiers))
	for i, t := range tiers {
		if t == nil {
			sig[i] = "-"
		} else {
			sig[i] = strconv.Itoa(*t)
		}
	}
	expert := "-"
	if expertOnly != nil {
		expert = "0"
		if *expertOnly {
			expert = "1"
		}
	}
	key := func(v string) string { return ToLower(Trim(v)) }
	return key(artist) + "|" + key(title) + "|" + key(charter) + "|" + strings.Join(sig, ",") + "|" + expert
}

// MergeKey is MergeKeyRaw of a search result.
func MergeKey(s model.SongResult) string {
	charter := ""
	if s.Charter != nil {
		charter = *s.Charter
	}
	return MergeKeyRaw(s.Artist, s.Title, charter, MergeTiers(s.Difficulties), s.ExpertOnly)
}

// MergeBoth joins the results of both databases without duplicate charts. Encore
// goes first, as its direct hosting is more reliable, except when sorting by
// downloads, which only RhythmVerse knows.
func MergeBoth(rv, encore []model.SongResult, sort model.SortKey) []model.SongResult {
	ordered := slices.Concat(encore, rv)
	if sort == model.SortDownloads {
		ordered = slices.Concat(rv, encore)
	}
	seen := make(map[string]bool, len(ordered))
	out := make([]model.SongResult, 0, len(ordered))
	for _, s := range ordered {
		if k := MergeKey(s); !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}

// ArtistSeparators count as spaces when matching an artist filter. The catalog
// applies the same ones in SQL.
var ArtistSeparators = []string{",", "&", "/", "(", ")", "[", "]", "+", ";", ":", ".", "-", `"`, "|"}

// ArtistWords returns an artist as space separated lowercase words, with a
// space at both ends.
func ArtistWords(s string) string {
	s = ToLower(s)
	for _, sep := range ArtistSeparators {
		s = strings.ReplaceAll(s, sep, " ")
	}
	return " " + Trim(spaceRunRe.ReplaceAllString(s, " ")) + " "
}
