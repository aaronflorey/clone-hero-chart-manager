// Package sng reads .sng (Songs Next Generation) containers: a header with the
// song tags and a file table, followed by the XOR-masked files. Clone Hero
// plays them only since 1.0, so they are usually unpacked into song folders.
package sng

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"strings"

	"golang.org/x/text/encoding/unicode"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

const magic = "SNGPKG"

// maxSection bounds the tag and file table sections of the header, whose sizes
// come from the file itself. Real ones are a few kilobytes.
const maxSection = 16 << 20

var (
	errShortHeader = errors.New("File ended before header could be parsed.")
	errShortFiles  = errors.New("File ended before all files could be parsed.")
	errCorrupt     = errors.New("The .sng header is corrupt.")
)

type fileEntry struct {
	name        string
	size, index uint64
}

type header struct {
	mask [16]byte
	// tags are the song.ini values and keys their order in the file.
	tags  map[string]string
	keys  []string
	files []fileEntry
}

// section reads one length prefixed section of the header and returns it
// without the entry count that starts it.
func section(r io.Reader) (entries []byte, count uint64, err error) {
	var size uint64
	if err := binary.Read(r, binary.LittleEndian, &size); err != nil {
		return nil, 0, shortHeader(err)
	}
	if size < 8 || size > maxSection {
		return nil, 0, errCorrupt
	}
	var buf bytes.Buffer
	if _, err := io.CopyN(&buf, r, int64(size)); err != nil {
		return nil, 0, shortHeader(err)
	}
	b := buf.Bytes()
	return b[8:], binary.LittleEndian.Uint64(b), nil
}

func shortHeader(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errShortHeader
	}
	return err
}

// cursor takes fields off a header section. After a field that does not fit,
// every further one is empty and bad is set.
type cursor struct {
	b   []byte
	bad bool
}

func (c *cursor) take(n int) []byte {
	if c.bad || n < 0 || n > len(c.b) {
		c.bad = true
		return nil
	}
	out := c.b[:n]
	c.b = c.b[n:]
	return out
}

func (c *cursor) number(n int) uint64 {
	var v [8]byte
	copy(v[:], c.take(n))
	return binary.LittleEndian.Uint64(v[:])
}

func (c *cursor) text(n int) string {
	s, err := unicode.UTF8.NewDecoder().String(string(c.take(n)))
	if err != nil {
		c.bad = true
	}
	return strings.TrimPrefix(s, "\ufeff")
}

// readHeader leaves r at the first byte of the first file.
func readHeader(r io.Reader) (*header, error) {
	var fixed struct {
		Magic   [len(magic)]byte
		Version uint32
		Mask    [16]byte
	}
	if err := binary.Read(r, binary.LittleEndian, &fixed); err != nil {
		return nil, shortHeader(err)
	}
	if string(fixed.Magic[:]) != magic {
		return nil, errCorrupt
	}
	h := &header{mask: fixed.Mask, tags: map[string]string{}}

	b, count, err := section(r)
	if err != nil {
		return nil, err
	}
	c := cursor{b: b}
	for ; count > 0 && !c.bad; count-- {
		key := c.text(int(int32(c.number(4))))
		value := c.text(int(int32(c.number(4))))
		if _, ok := h.tags[key]; !ok {
			h.keys = append(h.keys, key)
		}
		h.tags[key] = value
	}
	if c.bad {
		return nil, errCorrupt
	}

	b, count, err = section(r)
	if err != nil {
		return nil, err
	}
	c = cursor{b: b}
	for ; count > 0 && !c.bad; count-- {
		f := fileEntry{name: c.text(int(c.number(1)))}
		f.size = c.number(8)
		f.index = c.number(8)
		if f.size > math.MaxInt64 {
			return nil, errCorrupt
		}
		h.files = append(h.files, f)
	}
	if c.bad {
		return nil, errCorrupt
	}

	// The total size of the file data, which the file table already gives.
	if _, err := io.CopyN(io.Discard, r, 8); err != nil {
		return nil, shortHeader(err)
	}
	return h, nil
}

func openHeader(path string) (*header, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h, err := readHeader(f)
	if err != nil {
		return nil, fmt.Errorf("read .sng header of %s: %w", path, err)
	}
	return h, nil
}

// IsSNG detects a .sng file by its content, which is more reliable than the
// extension.
func IsSNG(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("cannot open file to detect .sng", "path", path, "error", err)
		}
		return false
	}
	defer f.Close()
	head := make([]byte, len(magic))
	_, err = io.ReadFull(f, head)
	return err == nil && string(head) == magic
}

// ReadMetadata returns the tags of a .sng file, which use the song.ini keys. It
// reports false when the header cannot be read.
func ReadMetadata(path string) (map[string]string, bool) {
	h, err := openHeader(path)
	if err != nil {
		slog.Warn("cannot read .sng metadata", "error", err)
		return nil, false
	}
	return h.tags, true
}

// PeekFileMeta returns the artist and title of a local file, or nil when they
// cannot be told cheaply. Only .sng files can: archives would need extracting.
func PeekFileMeta(path string) *model.FileMeta {
	if !IsSNG(path) {
		return nil
	}
	tags, ok := ReadMetadata(path)
	if !ok {
		return nil
	}
	first := func(a, b string) string {
		if tags[a] != "" {
			return songid.Trim(tags[a])
		}
		return songid.Trim(tags[b])
	}
	meta := model.FileMeta{Artist: first("artist", "band"), Title: first("name", "title")}
	if meta.Artist == "" && meta.Title == "" {
		return nil
	}
	return &meta
}

// unmask decodes file data in place. The key depends on the position inside the
// file, not inside the container, so a file can be read from its middle.
func unmask(data []byte, mask [16]byte, offset uint64) {
	for i := range data {
		pos := byte(offset + uint64(i))
		data[i] ^= mask[pos%16] ^ pos
	}
}
