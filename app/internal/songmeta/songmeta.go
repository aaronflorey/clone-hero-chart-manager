// Package songmeta reads and edits the metadata of a song folder: song.ini and
// the album art. Writing changes only the given keys and keeps unknown keys and
// the structure of the file.
package songmeta

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/unicode"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

const (
	space  = "[" + songid.SpaceClass + "]"
	maxArt = 6 << 20
)

// readKeys match "key = value" lines, one per key that is read.
var readKeys = compileKeys("name", "artist", "album", "genre", "year", "charter", "frets", "icon", "song_length",
	"diff_guitar", "diff_bass", "diff_drums", "diff_drums_real", "diff_vocals", "diff_keys", "diff_keys_real")

func compileKeys(keys ...string) map[string]*regexp.Regexp {
	out := make(map[string]*regexp.Regexp, len(keys))
	for _, k := range keys {
		out[k] = regexp.MustCompile(`(?m)^` + space + `*` + songid.FoldASCII(k) + space + `*=` + space + `*(.*)$`)
	}
	return out
}

// lineEnds are the other line terminators, which "^", "$" and "." must honor.
var lineEnds = strings.NewReplacer("\r", "\n", "\u2028", "\n", "\u2029", "\n")

// readText reads song.ini as UTF-8; invalid bytes become U+FFFD.
func readText(folder string) (string, error) {
	b, err := os.ReadFile(filepath.Join(folder, "song.ini"))
	if err != nil {
		return "", err
	}
	return unicode.UTF8.NewDecoder().String(string(b))
}

// readIni returns a lookup of the first value of a key in song.ini. It reports
// false when the file cannot be read.
func readIni(folder string) (func(key string) (string, bool), bool) {
	text, err := readText(folder)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("cannot read song.ini", "folder", folder, "error", err)
		}
		return nil, false
	}
	text = lineEnds.Replace(text)
	return func(key string) (string, bool) {
		m := readKeys[key].FindStringSubmatch(text)
		if m == nil {
			return "", false
		}
		return songid.Trim(m[1]), true
	}, true
}

// fields are the editable ones, in the order the editor offers them.
func fields(m *model.SongMeta) []struct {
	key   string
	value **string
} {
	return []struct {
		key   string
		value **string
	}{{"name", &m.Name}, {"artist", &m.Artist}, {"album", &m.Album}, {"genre", &m.Genre}, {"year", &m.Year}, {"charter", &m.Charter}}
}

// ReadMeta reads the editable fields of a song folder. Without a song.ini every
// field is absent.
func ReadMeta(folder string) model.SongMeta {
	var meta model.SongMeta
	get, ok := readIni(folder)
	if !ok {
		return meta
	}
	for _, f := range fields(&meta) {
		if v, ok := get(f.key); ok {
			*f.value = &v
		}
	}
	return meta
}

var (
	headerRe  = regexp.MustCompile(`^` + space + `*\[` + songid.FoldASCII("song") + `\]` + space + `*$`)
	newlineRe = regexp.MustCompile(`\r?\n`)
	breaksRe  = regexp.MustCompile(`[\r\n]+`)
)

// WriteMeta writes the given fields to song.ini: existing keys are replaced in
// place, missing ones are added below [Song]. A missing song.ini is created.
func WriteMeta(folder string, meta model.SongMeta) error {
	path := filepath.Join(folder, "song.ini")
	text, err := readText(folder)
	if errors.Is(err, fs.ErrNotExist) {
		text = "[Song]\n"
	} else if err != nil {
		return fmt.Errorf("read song.ini: %w", err)
	}
	eol := "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
	}
	lines := newlineRe.Split(text, -1)

	header := slices.IndexFunc(lines, headerRe.MatchString)
	if header < 0 {
		lines, header = slices.Insert(lines, 0, "[Song]"), 0
	}
	for _, f := range fields(&meta) {
		if *f.value == nil {
			continue
		}
		// A line break in a value would add a line to the file.
		value := songid.Trim(breaksRe.ReplaceAllString(**f.value, " "))
		re := regexp.MustCompile(`^(` + space + `*` + songid.FoldASCII(f.key) + space + `*=)[^\n\r\x{2028}\x{2029}]*$`)
		if i := slices.IndexFunc(lines, re.MatchString); i >= 0 {
			lines[i] = re.FindStringSubmatch(lines[i])[1] + " " + value
		} else {
			lines = slices.Insert(lines, header+1, f.key+" = "+value)
		}
	}

	// Through a temporary file, so a crash cannot leave a truncated song.ini.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, eol)), 0o666); err != nil {
		return fmt.Errorf("write song.ini: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("write song.ini: %w", err)
	}
	return nil
}

// ReadAlbumArt returns the album art of a song folder as a data URI, or nil
// when there is none or it is too large to show.
func ReadAlbumArt(folder string) *string {
	for _, name := range []string{"album.png", "album.jpg", "album.jpeg", "album.webp"} {
		data, err := readAtMost(filepath.Join(folder, name), maxArt+1)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				slog.Warn("cannot read album art", "folder", folder, "file", name, "error", err)
			}
			continue
		}
		if len(data) > maxArt {
			return nil
		}
		ext := strings.TrimPrefix(filepath.Ext(name), ".")
		if ext == "jpg" {
			ext = "jpeg"
		}
		uri := "data:image/" + ext + ";base64," + base64.StdEncoding.EncodeToString(data)
		return &uri
	}
	return nil
}

func readAtMost(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

var intRe = regexp.MustCompile(`^[+-]?[0-9]+`)

// number reads the leading integer of a value, ignoring what follows it.
func number(v string) (float64, bool) {
	n, err := strconv.ParseFloat(intRe.FindString(v), 64)
	return n, err == nil
}

// ReadInfo reads the library details of a song from song.ini alone. unrated are
// the instruments the file has no diff_* key for at all, as in older
// conversions; the chart tells whether they are there. ok is false without a
// readable song.ini. Rel is left empty.
func ReadInfo(folder string) (info model.LibSongInfo, unrated []string, ok bool) {
	get, ok := readIni(folder)
	if !ok {
		return info, nil, false
	}
	text := func(key string) string {
		v, _ := get(key)
		return v
	}
	// A tier of 0 or less means the instrument is not charted.
	diff := func(keys ...string) *int {
		for _, key := range keys {
			v, _ := get(key)
			if n, ok := number(v); ok && n > 0 {
				tier := int(min(n, 6))
				return &tier
			}
		}
		return nil
	}

	info.Title = text("name")
	info.Artist = text("artist")
	if v, ok := get("charter"); ok {
		info.Charter = v
	} else {
		info.Charter = text("frets")
	}
	info.Album = text("album")
	info.Genre = text("genre")
	info.Source = GameName(text("icon"))
	if n, ok := number(text("year")); ok && math.Abs(n) < 1<<53 {
		year := int(n)
		info.Year = &year
	}
	if ms, ok := number(text("song_length")); ok {
		seconds := math.Floor(ms/1000 + 0.5)
		info.LengthSeconds = &seconds
	}
	info.Difficulties = model.InstrumentDifficulties{
		Guitar: diff("diff_guitar"),
		Bass:   diff("diff_bass"),
		Drums:  diff("diff_drums", "diff_drums_real"),
		Vocals: diff("diff_vocals"),
		Keys:   diff("diff_keys", "diff_keys_real"),
	}
	for _, inst := range []struct {
		name string
		keys []string
	}{
		{"guitar", []string{"diff_guitar"}},
		{"bass", []string{"diff_bass"}},
		{"drums", []string{"diff_drums", "diff_drums_real"}},
		{"vocals", []string{"diff_vocals"}},
		{"keys", []string{"diff_keys", "diff_keys_real"}},
	} {
		if !slices.ContainsFunc(inst.keys, func(k string) bool { _, has := get(k); return has }) {
			unrated = append(unrated, inst.name)
		}
	}
	return info, unrated, true
}
