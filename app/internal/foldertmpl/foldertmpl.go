// Package foldertmpl renders the chart folder template, which names both where
// a chart goes and what its folder is called:
//
//	{genre}/{artist}/{artist} - {title}
//
// Everything before the last "/" is subfolders of Songs, the last segment is the
// chart folder. The UI previews templates with the same rules.
package foldertmpl

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// Default is the template used when none is set.
const Default = "{artist} - {title}"

// Song is the metadata a template can use.
type Song struct {
	Artist  string
	Title   string
	Album   string
	Genre   string
	Year    *int
	Charter string
	// Source is the game the song is from, "" when there is none.
	Source string
}

// Folder is a rendered template.
type Folder struct {
	// Dirs are sanitized subfolders inside Songs.
	Dirs []string
	// Name of the chart folder, never empty.
	Name string
}

const s = "[" + songid.SpaceClass + "]"

var (
	trailingDotsRe = regexp.MustCompile(`[. ]+$`)
	reservedRe     = regexp.MustCompile(`^(?:` + songid.FoldASCII("con") + `|` + songid.FoldASCII("prn") + `|` + songid.FoldASCII("aux") + `|` + songid.FoldASCII("nul") +
		`|` + songid.FoldASCII("com") + `[1-9]|` + songid.FoldASCII("lpt") + `[1-9])(\.[^\n\r\x{2028}\x{2029}]*)?$`)
	forbiddenRe    = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
	spaceRunRe     = regexp.MustCompile(s + `+`)
	trailingDashRe = regexp.MustCompile(`(` + s + `+-)+$`)
	leadingDashRe  = regexp.MustCompile(`^(-` + s + `+)+`)
	bracketTagRe   = regexp.MustCompile(s + `*[(\[]` + s + `*\{(\w+)\}` + s + `*[)\]]`)
	tagRe          = regexp.MustCompile(`\{(\w+)\}`)
)

// An unknown tag renders empty, which the preview makes visible.
func tagValue(song Song, tag string) string {
	switch strings.ToLower(tag) {
	case "artist":
		return song.Artist
	case "title", "name": // "name" is what Bridge calls it
		return song.Title
	case "charter":
		return song.Charter
	case "source":
		return cmp.Or(song.Source, "Other")
	case "album":
		return song.Album
	case "genre":
		return song.Genre
	case "year":
		if song.Year != nil {
			return strconv.Itoa(*song.Year)
		}
	}
	return ""
}

// PortableName makes a name safe for Windows on every system, so libraries stay
// portable: trailing dots and spaces are silently dropped there, and reserved
// names create folders that cannot be opened.
func PortableName(name string) string {
	name = trailingDotsRe.ReplaceAllString(name, "")
	if reservedRe.MatchString(name) {
		return name + "_"
	}
	return name
}

// CleanSegment sanitizes one path segment; the result may be empty. It drops
// "/" and "\", so a tag value such as "AC/DC" never creates a folder level.
func CleanSegment(segment string) string {
	out := forbiddenRe.ReplaceAllString(segment, "")
	out = truncate(songid.Trim(spaceRunRe.ReplaceAllString(out, " ")), 120)
	// An empty tag leaves a stub of its separator ("Metallica -").
	out = leadingDashRe.ReplaceAllString(trailingDashRe.ReplaceAllString(out, ""), "")
	return PortableName(songid.Trim(out))
}

// truncate cuts to limit UTF-16 units. A surrogate pair cut in half becomes
// U+FFFD, as the file system would store it.
func truncate(v string, limit int) string {
	units := 0
	for i, r := range v {
		n := utf16.RuneLen(r)
		if units+n > limit {
			if units < limit {
				return v[:i] + "\ufffd"
			}
			return v[:i]
		}
		units += n
	}
	return v
}

func substitute(segment string, song Song) string {
	// A bracket around an empty tag goes away, rather than leaving "()".
	segment = bracketTagRe.ReplaceAllStringFunc(segment, func(m string) string {
		if songid.Trim(tagValue(song, bracketTagRe.FindStringSubmatch(m)[1])) == "" {
			return ""
		}
		return m
	})
	return tagRe.ReplaceAllStringFunc(segment, func(m string) string {
		return tagValue(song, m[1:len(m)-1])
	})
}

func usable(segment string) bool {
	return segment != "" && segment != "." && segment != ".."
}

// Render applies a template to a song. Subfolders that render empty are
// dropped, and an empty folder name falls back to "Artist - Title", then
// "Unknown".
func Render(song Song, template string) Folder {
	template = songid.Trim(template)
	if template == "" {
		template = Default
	}
	var parts []string
	for _, p := range strings.FieldsFunc(template, func(r rune) bool { return r == '/' || r == '\\' }) {
		if songid.Trim(p) != "" {
			parts = append(parts, p)
		}
	}
	last := ""
	if len(parts) > 0 {
		last, parts = parts[len(parts)-1], parts[:len(parts)-1]
	}

	folder := Folder{Dirs: []string{}}
	for _, p := range parts {
		if d := CleanSegment(substitute(p, song)); usable(d) {
			folder.Dirs = append(folder.Dirs, d)
		}
	}
	folder.Name = CleanSegment(substitute(last, song))
	if !usable(folder.Name) {
		var fallback []string
		for _, v := range []string{song.Artist, song.Title} {
			if c := CleanSegment(v); c != "" {
				fallback = append(fallback, c)
			}
		}
		folder.Name = strings.Join(fallback, " - ")
	}
	if !usable(folder.Name) {
		folder.Name = "Unknown"
	}
	return folder
}

// Preview renders the relative path shown in the UI, e.g.
// "Rock\Metallica\Metallica - One".
func Preview(song Song, template string) string {
	f := Render(song, template)
	return strings.Join(append(f.Dirs, f.Name), `\`)
}
