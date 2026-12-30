package sng

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

const (
	// headerBytes is how much is fetched for the header; file tables are much
	// smaller.
	headerBytes = 64 << 10
	// codecHeadBytes of the audio file hold the codec header pages.
	codecHeadBytes = 16 << 10
	// audioBytes is about 30 s of Opus with a margin.
	audioBytes = 512 << 10

	rangeTimeout = 15 * time.Second
)

var (
	audioRe   = regexp.MustCompile(`\.(?:` + songid.FoldASCII("opus") + `|` + songid.FoldASCII("ogg") + `)$`)
	previewRe = regexp.MustCompile(`^` + songid.FoldASCII("preview") + `\.`)
	songRe    = regexp.MustCompile(`^` + songid.FoldASCII("song") + `\.`)
	intRe     = regexp.MustCompile(`^[+-]?[0-9]+`)
)

type previewer struct {
	ctx       context.Context
	client    *http.Client
	userAgent string
	url       string
}

// fetch returns a range of the remote file. A server that ignores Range would
// send the whole file, which is what this avoids, so only 206 is accepted.
func (p previewer) fetch(start uint64, size int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(p.ctx, rangeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.userAgent)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+uint64(size)-1))
	res, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("range request returned HTTP %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, int64(size)))
}

// FetchPreview cuts an audio preview of exactly this chart out of a remote .sng
// file with a few range requests, without downloading it. It returns nil when
// that is not possible; the caller then falls back to an online preview.
func FetchPreview(ctx context.Context, client *http.Client, appVersion, url string) *model.SNGPreview {
	preview, err := previewer{ctx, client, "ChartStudio/" + appVersion, url}.cut()
	if err != nil {
		slog.Warn("no .sng preview", "url", url, "error", err)
		return nil
	}
	return preview
}

func (p previewer) cut() (*model.SNGPreview, error) {
	head, err := p.fetch(0, headerBytes)
	if err != nil {
		return nil, fmt.Errorf("fetch header: %w", err)
	}
	h, err := readHeader(bytes.NewReader(head))
	if err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}
	audio, ready, ok := previewAudio(h.files)
	if !ok || audio.size == 0 {
		return nil, errors.New("no playable audio in the chart")
	}
	if audio.index > math.MaxInt64-audio.size {
		return nil, errCorrupt
	}
	fetchAudio := func(from uint64, limit int) ([]byte, error) {
		data, err := p.fetch(audio.index+from, int(min(uint64(limit), audio.size-from)))
		if err != nil {
			return nil, fmt.Errorf("fetch audio: %w", err)
		}
		unmask(data, h.mask, from)
		return data, nil
	}

	var start uint64
	// A preview.* file is already the excerpt; only a full song is skipped into.
	if !ready {
		start = previewStart(h.tags, audio.size)
	}

	intro, err := fetchAudio(0, codecHeadBytes)
	if err != nil {
		return nil, err
	}
	introEnd := audioStartOffset(intro)
	if introEnd <= 0 {
		return nil, errors.New("no Ogg header pages at the start of the audio")
	}
	if start <= uint64(introEnd) {
		data, err := fetchAudio(0, audioBytes)
		if err != nil {
			return nil, err
		}
		return &model.SNGPreview{Data: data, Mime: "audio/ogg", FromStart: true}, nil
	}

	mid, err := fetchAudio(start, audioBytes)
	if err != nil {
		return nil, err
	}
	cut := findPageBoundary(mid)
	if cut < 0 {
		return nil, errors.New("no Ogg page boundary at the preview position")
	}
	data := slices.Concat(intro[:min(introEnd, len(intro))], mid[cut:])
	return &model.SNGPreview{Data: data, Mime: "audio/ogg"}, nil
}

// previewAudio picks the file to play; ready means it is the charter's own
// excerpt. A chart with stems lists guitar.opus first, so "the first audio
// file" would play the guitar alone: preview.*, then the song.* mix, then
// anything.
func previewAudio(files []fileEntry) (audio fileEntry, ready, ok bool) {
	for i, name := range []*regexp.Regexp{previewRe, songRe, audioRe} {
		for _, f := range files {
			if audioRe.MatchString(f.name) && name.MatchString(f.name) {
				return f, i == 0, true
			}
		}
	}
	return fileEntry{}, false, false
}

// previewStart estimates the byte of a song at preview_start_time. Opus has a
// variable bit rate, so this is only close to the intended spot.
func previewStart(tags map[string]string, size uint64) uint64 {
	previewMs, okPreview := tagNumber(tags, "preview_start_time")
	lengthMs, okLength := tagNumber(tags, "song_length")
	if !okPreview || !okLength || previewMs <= 0 || previewMs >= lengthMs {
		return 0
	}
	start := uint64(float64(size) * (previewMs / lengthMs))
	// Keep room for a whole preview.
	return min(start, size-min(size, audioBytes))
}

// tagNumber reads the leading integer of a tag. Missing values are often -1, so
// negative numbers count as missing.
func tagNumber(tags map[string]string, key string) (float64, bool) {
	digits := intRe.FindString(songid.Trim(tags[key]))
	n, err := strconv.ParseFloat(digits, 64)
	return n, err == nil && n >= 0
}

type oggPage struct {
	// size is the whole page, header and segments.
	size int
	// granule is the position in samples, 0 for header pages.
	granule uint64
}

// readOggPage reads "OggS", version, type, granule(8), serial(4), sequence(4),
// checksum(4), segment count and the segment table.
func readOggPage(b []byte, pos int) (oggPage, bool) {
	if pos+27 > len(b) || string(b[pos:pos+4]) != "OggS" || b[pos+4] != 0 {
		return oggPage{}, false
	}
	segments := int(b[pos+26])
	tableEnd := pos + 27 + segments
	if tableEnd > len(b) {
		return oggPage{}, false
	}
	size := 27 + segments
	for _, n := range b[tableEnd-segments : tableEnd] {
		size += int(n)
	}
	return oggPage{size: size, granule: binary.LittleEndian.Uint64(b[pos+6:])}, true
}

// audioStartOffset is where the codec header pages end: the first page with a
// non-zero granule. This works for Opus and Vorbis.
func audioStartOffset(b []byte) int {
	pos := 0
	for pos < len(b) {
		page, ok := readOggPage(b, pos)
		if !ok || page.granule > 0 {
			break
		}
		pos += page.size
	}
	return pos
}

// findPageBoundary finds the first page in a block. "OggS" can occur by chance
// in audio data, so another page must follow right after.
func findPageBoundary(b []byte) int {
	for i := 0; i+27 < len(b); i++ {
		if page, ok := readOggPage(b, i); ok {
			if _, ok := readOggPage(b, i+page.size); ok {
				return i
			}
		}
	}
	return -1
}
