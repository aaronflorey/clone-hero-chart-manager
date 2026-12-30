package sng

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/foldertmpl"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

var forbiddenRe = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

// FolderName turns a name from a file or a database into one safe path element:
// no separators, no "." or "..", nothing Windows rejects.
func FolderName(name string) string {
	if safe := foldertmpl.PortableName(songid.Trim(forbiddenRe.ReplaceAllString(name, "_"))); safe != "" {
		return safe
	}
	return "song"
}

// Extract unpacks a .sng file into a folder of outDir named after name
// ("Artist - Title"), writing a song.ini from the header tags and then every
// file. It returns the folder.
func Extract(ctx context.Context, sngPath, outDir, name string) (string, error) {
	songDir := filepath.Join(outDir, FolderName(name))
	if err := os.MkdirAll(songDir, 0o777); err != nil {
		return "", fmt.Errorf("unpack %s: %w", sngPath, err)
	}
	f, err := os.Open(sngPath)
	if err != nil {
		return "", fmt.Errorf("unpack .sng: %w", err)
	}
	defer f.Close()
	r := bufio.NewReader(f)
	h, err := readHeader(r)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(songDir, "song.ini"), songIni(h), 0o666); err != nil {
		return "", fmt.Errorf("unpack %s: %w", sngPath, err)
	}
	// The files follow the header back to back, in table order.
	for _, entry := range h.files {
		data := &unmaskReader{ctx: ctx, r: r, mask: h.mask}
		if err := writeFile(filepath.Join(songDir, FolderName(entry.name)), data, int64(entry.size)); err != nil {
			if errors.Is(err, io.EOF) {
				return "", errShortFiles
			}
			return "", fmt.Errorf("unpack %q from %s: %w", entry.name, sngPath, err)
		}
	}
	return songDir, nil
}

// writeFile copies size bytes of r into a new file and returns io.EOF when r
// ends before that.
func writeFile(path string, r io.Reader, size int64) (err error) {
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	_, err = io.CopyN(out, r, size)
	return err
}

type unmaskReader struct {
	ctx  context.Context
	r    io.Reader
	mask [16]byte
	pos  uint64
}

func (u *unmaskReader) Read(p []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := u.r.Read(p)
	unmask(p[:n], u.mask, u.pos)
	u.pos += uint64(n)
	return n, err
}

// iniDefaults are the known song.ini keys in the order they are written, with
// the values that are left out as meaning nothing.
var iniDefaults = [][2]string{
	{"name", "Unknown Name"},
	{"artist", "Unknown Artist"},
	{"album", "Unknown Album"},
	{"genre", "Unknown Genre"},
	{"year", "Unknown Year"},
	{"charter", "Unknown Charter"},
	{"song_length", "0"},
	{"diff_band", "-1"},
	{"diff_guitar", "-1"},
	{"diff_guitar_coop", "-1"},
	{"diff_rhythm", "-1"},
	{"diff_bass", "-1"},
	{"diff_drums", "-1"},
	{"diff_drums_real", "-1"},
	{"diff_keys", "-1"},
	{"diff_guitarghl", "-1"},
	{"diff_guitar_coop_ghl", "-1"},
	{"diff_rhythm_ghl", "-1"},
	{"diff_bassghl", "-1"},
	{"diff_vocals", "-1"},
	{"preview_start_time", "-1"},
	{"icon", ""},
	{"loading_phrase", ""},
	{"album_track", "16000"},
	{"playlist_track", "16000"},
	{"playlist", ""},
	{"modchart", "False"},
	{"delay", "0"},
	{"hopo_frequency", "0"},
	{"eighthnote_hopo", "False"},
	{"multiplier_note", "0"},
	{"video_start_time", "0"},
	{"five_lane_drums", "False"},
	{"pro_drums", "False"},
	{"end_events", "True"},
}

func songIni(h *header) []byte {
	var b strings.Builder
	b.WriteString("[song]\n")
	line := func(key string) { b.WriteString(key + " = " + h.tags[key] + "\n") }
	for _, d := range iniDefaults {
		if v := h.tags[d[0]]; v != "" && v != d[1] {
			line(d[0])
		}
	}
	for _, key := range h.keys {
		if !slices.ContainsFunc(iniDefaults, func(d [2]string) bool { return d[0] == key }) {
			line(key)
		}
	}
	return []byte(b.String())
}
