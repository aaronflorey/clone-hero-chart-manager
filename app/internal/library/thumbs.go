package library

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"golang.org/x/image/draw"
)

const (
	thumbSize   = 112
	coverSize   = 320
	jpegQuality = 82
)

var artNames = []string{"album.png", "album.jpg", "album.jpeg", "album.webp"}

// thumbCache keys by path, modification time and size, so changed art is made
// anew. A nil value is art that cannot be shown.
type thumbCache struct {
	mu    sync.Mutex
	items map[string]*string
}

func (c *thumbCache) get(key string, render func() *string) *string {
	c.mu.Lock()
	v, ok := c.items[key]
	c.mu.Unlock()
	if ok {
		return v
	}
	v = render()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = map[string]*string{}
	}
	c.items[key] = v
	return v
}

// decodeArt reads PNG or JPEG, told by content; album art often has the wrong
// extension. Other formats are not shown.
func decodeArt(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var magic [2]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	switch magic {
	case [2]byte{0x89, 'P'}:
		return png.Decode(f)
	case [2]byte{0xff, 0xd8}:
		return jpeg.Decode(f)
	}
	return nil, image.ErrFormat
}

// thumbnail is a size x size JPEG data URI of the image at path.
func thumbnail(path string, size int) (string, error) {
	src, err := decodeArt(path)
	if err != nil {
		return "", err
	}
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, dst, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return "", fmt.Errorf("encode thumbnail: %w", err)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes()), nil
}

func (l *Library) albumThumb(folder string, size int) *string {
	for _, name := range artNames {
		path := filepath.Join(folder, name)
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		key := fmt.Sprintf("%s|%d|%d", path, info.ModTime().UnixNano(), size)
		return l.thumbs.get(key, func() *string {
			uri, err := thumbnail(path, size)
			if err != nil {
				slog.Warn("cannot show album art", "path", path, "error", err)
				return nil
			}
			return &uri
		})
	}
	return nil
}

func (l *Library) albumArt(rels []string, size int) map[string]*string {
	got := make([]*string, len(rels))
	forEach(len(rels), min(runtime.NumCPU(), 4), func(i int) {
		abs, err := l.abs(rels[i])
		if err != nil {
			slog.Warn("skipping album art", "rel", rels[i], "error", err)
			return
		}
		got[i] = l.albumThumb(abs, size)
	})
	out := make(map[string]*string, len(rels))
	for i, rel := range rels {
		out[rel] = got[i]
	}
	return out
}

// AlbumThumbs returns small album art of songs, nil where there is none.
func (l *Library) AlbumThumbs(rels []string) map[string]*string {
	return l.albumArt(rels, thumbSize)
}

// AlbumCovers returns larger album art of songs, nil where there is none.
func (l *Library) AlbumCovers(rels []string) map[string]*string {
	return l.albumArt(rels, coverSize)
}
