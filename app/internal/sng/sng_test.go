package sng_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sng"
)

type file struct {
	name string
	data []byte
}

// container builds a .sng the way the format lays it out.
func container(tags [][2]string, files []file) []byte {
	mask := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	le := binary.LittleEndian
	meta := le.AppendUint64(nil, uint64(len(tags)))
	for _, tag := range tags {
		for _, v := range tag {
			meta = append(le.AppendUint32(meta, uint32(len(v))), v...)
		}
	}
	tableSize := 8
	for _, f := range files {
		tableSize += 1 + len(f.name) + 16
	}
	out := append(le.AppendUint32([]byte("SNGPKG"), 1), mask[:]...)
	out = append(le.AppendUint64(out, uint64(len(meta))), meta...)
	offset := len(out) + 8 + tableSize + 8
	out = le.AppendUint64(le.AppendUint64(out, uint64(tableSize)), uint64(len(files)))
	var body []byte
	for _, f := range files {
		out = append(append(out, byte(len(f.name))), f.name...)
		out = le.AppendUint64(le.AppendUint64(out, uint64(len(f.data))), uint64(offset+len(body)))
		for i, b := range f.data {
			body = append(body, b^mask[i%256%16]^byte(i))
		}
	}
	return append(le.AppendUint64(out, uint64(len(body))), body...)
}

func save(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "song.sng")
	if err := os.WriteFile(path, data, 0o666); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExtractStaysInItsFolder(t *testing.T) {
	long := bytes.Repeat([]byte("abc"), 100000)
	path := save(t, container(
		[][2]string{{"name", "Title"}, {"diff_guitar", "-1"}, {"extra", ""}},
		[]file{{"../../escape", []byte("1")}, {"..", []byte("2")}, {`a\b.ogg`, long}, {"CON", nil}},
	))
	out := filepath.Join(t.TempDir(), "out")
	dir, err := sng.Extract(context.Background(), path, out, "../AC/DC - T.")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(dir) != out {
		t.Fatalf("folder %q is outside %q", dir, out)
	}
	want := map[string][]byte{
		".._.._escape": []byte("1"), "song": []byte("2"), "a_b.ogg": long, "CON_": {},
		"song.ini": []byte("[song]\nname = Title\nextra = \n"),
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(want) {
		t.Fatalf("got %v", entries)
	}
	for name, data := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("%s: %d bytes, %v", name, len(got), err)
		}
	}
}

func TestDamagedFiles(t *testing.T) {
	good := container([][2]string{{"artist", " A "}, {"name", "N"}}, []file{{"notes.chart", []byte("0123456789")}})
	huge := slices.Clone(good)
	binary.LittleEndian.PutUint64(huge[26:], 1<<60) // tag section size

	for name, tc := range map[string]struct {
		data     []byte
		readable bool
		err      string
	}{
		"truncated data":   {good[:len(good)-1], true, "File ended before all files could be parsed."},
		"truncated header": {good[:40], false, "File ended before header could be parsed."},
		"absurd size":      {huge, false, "The .sng header is corrupt."},
	} {
		t.Run(name, func(t *testing.T) {
			path := save(t, tc.data)
			if meta := sng.PeekFileMeta(path); (meta != nil) != tc.readable || (meta != nil && meta.Artist != "A") {
				t.Errorf("meta %+v", meta)
			}
			_, err := sng.Extract(context.Background(), path, t.TempDir(), "x")
			if err == nil || err.Error() != tc.err {
				t.Errorf("error %v, want %q", err, tc.err)
			}
		})
	}
}

// page is one Ogg page with a single segment.
func page(granule uint64, fill byte) []byte {
	p := binary.LittleEndian.AppendUint64([]byte("OggS\x00\x00"), granule)
	p = append(p, make([]byte, 12)...)
	p = append(p, 1, 200)
	return append(p, bytes.Repeat([]byte{fill}, 200)...)
}

func TestFetchPreviewCutsAtPreviewStart(t *testing.T) {
	header := page(0, 'h')
	audio := slices.Clone(header)
	for i := range 6000 {
		audio = append(audio, page(uint64(i+1), byte(i))...)
	}
	data := container([][2]string{{"preview_start_time", "50000"}, {"song_length", "100000"}},
		[]file{{"guitar.opus", []byte("stem")}, {"song.opus", audio}})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/no-ranges" {
			w.Write(data)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()

	got := sng.FetchPreview(context.Background(), server.Client(), "1.0", server.URL+"/song.sng")
	if got == nil {
		t.Fatal("no preview")
	}
	rest, found := bytes.CutPrefix(got.Data, header)
	// The excerpt is the codec header, then whole pages from the middle.
	if !found || got.FromStart || !strings.HasPrefix(string(rest), "OggS") {
		t.Fatalf("fromStart %v, header %v", got.FromStart, found)
	}
	if at := bytes.Index(audio, rest[:233]); at < len(audio)/2 || at > len(audio)/2+233 {
		t.Errorf("excerpt starts at %d of %d", at, len(audio))
	}
	if p := sng.FetchPreview(context.Background(), server.Client(), "1.0", server.URL+"/no-ranges"); p != nil {
		t.Error("a server without ranges must give no preview")
	}
}
