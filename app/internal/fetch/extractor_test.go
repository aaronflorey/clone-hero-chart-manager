package fetch_test

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/fetch"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sevenziptest"
)

// song has non-ASCII names, content that compresses and a marker in each file,
// so that a test can damage exactly one.
var song = map[string]string{
	"Песня 日本/ноты.chart": "NOTES-" + strings.Repeat("768 = N 0 0\n", 200),
	"Песня 日本/фон.mp4":    "VIDEO-" + strings.Repeat("frame data ", 100),
	"Песня 日本/song.ini":   "INI-ini-ini-ini",
}

func write(t *testing.T, path string, data []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// archive saves data under a name that says nothing about its format.
func archive(t *testing.T, data []byte) string {
	t.Helper()
	return write(t, filepath.Join(t.TempDir(), "download"), data)
}

// pack archives song with 7-Zip, without which the test is skipped.
func pack(t *testing.T, name string, args ...string) string {
	t.Helper()
	tool := sevenziptest.Find()
	if tool == "" {
		t.Skip("7-Zip is not installed")
	}
	src, out := t.TempDir(), filepath.Join(t.TempDir(), name)
	for name, data := range song {
		write(t, filepath.Join(src, filepath.FromSlash(name)), []byte(data))
	}
	cmd := exec.Command(tool, append(append([]string{"a"}, args...), out, ".")...)
	cmd.Dir = src
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("7-Zip: %v\n%s", err, output)
	}
	return out
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type member struct {
	name, data string
	link       bool // a symbolic link to data
}

func makeZip(t *testing.T, members ...member) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, m := range members {
		h := &zip.FileHeader{Name: m.name, Method: zip.Store}
		if m.link {
			h.SetMode(fs.ModeSymlink | 0o777)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(m.data))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func gzipped(data []byte) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write(data)
	w.Close()
	return b.Bytes()
}

// tree reads the files below root, which must all be regular.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == root {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			t.Errorf("%s is not a regular file", p)
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		files[filepath.ToSlash(rel)] = string(read(t, p))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func extract(t *testing.T, path string) (map[string]string, []string, error) {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "out")
	skipped, err := fetch.Extract(context.Background(), path, dest)
	return tree(t, dest), skipped, err
}

func TestExtractFormats(t *testing.T) {
	// The names of the output must not depend on the locale.
	t.Setenv("LC_ALL", "C")
	archives := map[string]func(*testing.T) string{
		"zip deflate":  func(t *testing.T) string { return pack(t, "a.zip", "-mm=Deflate") },
		"7z LZMA2":     func(t *testing.T) string { return pack(t, "a.7z") },
		"7z BCJ2":      func(t *testing.T) string { return pack(t, "a.7z", "-m0=BCJ2", "-m1=LZMA") },
		"7z PPMd":      func(t *testing.T) string { return pack(t, "a.7z", "-m0=PPMd") },
		"split 7z":     func(t *testing.T) string { return pack(t, "a.7z", "-m0=Copy", "-v1k") + ".001" },
		"split zip":    func(t *testing.T) string { return pack(t, "a.zip", "-v1k") + ".001" },
		"no extension": func(t *testing.T) string { return archive(t, read(t, pack(t, "a.7z"))) },
		"wildcard in the name": func(t *testing.T) string {
			path := pack(t, "ab.zip")
			write(t, filepath.Join(filepath.Dir(path), "a?.zip"), read(t, path))
			return filepath.Join(filepath.Dir(path), "a?.zip")
		},
	}
	for name, build := range archives {
		t.Run(name, func(t *testing.T) {
			if platform.IsWindows && name == "wildcard in the name" {
				t.Skip("not a Windows file name")
			}
			got, skipped, err := extract(t, build(t))
			if err != nil || len(skipped) != 0 || !maps.Equal(got, song) {
				t.Errorf("got %q, skipped %q, error %v", slices.Collect(maps.Keys(got)), skipped, err)
			}
		})
	}
}

func TestExtractUnsupportedZip(t *testing.T) {
	_, _, err := extract(t, pack(t, "a.zip", "-mm=Deflate64"))
	if err == nil || errors.Is(err, fetch.ErrCorrupted) || !strings.Contains(err.Error(), "unsupported") {
		t.Errorf("got %v", err)
	}
}

func TestExtractCompressedTar(t *testing.T) {
	tarred := []byte("not unpacked any further")
	got, _, err := extract(t, write(t, filepath.Join(t.TempDir(), "pack.tar.gz"), gzipped(tarred)))
	if want := map[string]string{"pack.tar": string(tarred)}; err != nil || !maps.Equal(got, want) {
		t.Errorf("got %q, error %v", slices.Collect(maps.Keys(got)), err)
	}
}

func TestExtractRar(t *testing.T) {
	solid := map[string]string{}
	for i := 1; i <= 9; i++ {
		solid[fmt.Sprintf("file%d.txt", i)] = fmt.Sprintf("file%d\n", i)
	}
	ini := "[song]\nname=Same\n"
	for name, want := range map[string]map[string]string{
		"solid-rar4.rar": solid,
		// RAR 5 stores identical files once and refers to it from the others.
		"references.rar": {"song/song.ini": ini, "song/b/song.ini": ini},
	} {
		got, skipped, err := extract(t, filepath.Join("testdata", name))
		if err != nil || len(skipped) != 0 || !maps.Equal(got, want) {
			t.Errorf("%s: got %q, skipped %q, error %v", name, got, skipped, err)
		}
	}
}

func TestExtractDamage(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	for name, args := range map[string][]string{"zip": {"-mx0"}, "7z": {"-m0=Copy"}} {
		t.Run(name, func(t *testing.T) {
			damaged := func(markers ...string) string {
				data := read(t, pack(t, "a."+name, args...))
				for _, marker := range markers {
					i := bytes.Index(data, []byte(marker))
					if i < 0 {
						t.Fatalf("no %q in the archive", marker)
					}
					data[i] ^= 0xff
				}
				return archive(t, data)
			}

			got, skipped, err := extract(t, damaged("VIDEO-"))
			want := maps.Clone(song)
			delete(want, "Песня 日本/фон.mp4")
			if err != nil || !slices.Equal(skipped, []string{"фон.mp4"}) || !maps.Equal(got, want) {
				t.Errorf("damaged video: got %q, skipped %q, error %v", slices.Collect(maps.Keys(got)), skipped, err)
			}
			for _, markers := range [][]string{{"NOTES-"}, {"NOTES-", "VIDEO-"}} {
				if _, _, err := extract(t, damaged(markers...)); !errors.Is(err, fetch.ErrCorrupted) {
					t.Errorf("damaged %v: %v", markers, err)
				}
			}
		})
	}
}

func TestExtractRejects(t *testing.T) {
	cut := func(t *testing.T, data []byte, keep int) string { return archive(t, data[:keep]) }
	// The video is cut in the middle and the notes after it are lost, which must
	// not pass for a damaged video alone.
	cutZip := func(t *testing.T) string {
		data := makeZip(t, member{name: "video.mp4", data: strings.Repeat("v", 1000)}, member{name: "notes.chart", data: "n"})
		return cut(t, data, 500)
	}
	tests := map[string]struct {
		path func(*testing.T) string
		want error
	}{
		"web page":       {func(t *testing.T) string { return archive(t, []byte("<!DOCTYPE html><html></html>")) }, fetch.ErrNotArchive},
		"not really zip": {func(t *testing.T) string { return archive(t, []byte("PKgarbage")) }, fetch.ErrNotArchive},
		"cut off zip":    {cutZip, fetch.ErrCorrupted},
		"cut off gzip": {func(t *testing.T) string {
			data := gzipped([]byte("song"))
			return cut(t, data, len(data)-4)
		}, fetch.ErrCorrupted},
		"encrypted zip":      {func(t *testing.T) string { return pack(t, "a.zip", "-psecret") }, fetch.ErrCorrupted},
		"encrypted 7z":       {func(t *testing.T) string { return pack(t, "a.7z", "-psecret") }, fetch.ErrCorrupted},
		"encrypted 7z names": {func(t *testing.T) string { return pack(t, "a.7z", "-psecret", "-mhe=on") }, fetch.ErrCorrupted},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, skipped, err := extract(t, test.path(t))
			if !errors.Is(err, test.want) || err.Error() != test.want.Error() {
				t.Errorf("got %v, skipped %q, want %v", err, skipped, test.want)
			}
		})
	}
}

func TestExtractStaysInside(t *testing.T) {
	data := makeZip(t, member{name: "../../up.txt", data: "a"}, member{name: "/abs/root.txt", data: "b"}, member{name: `..\..\back.txt`, data: "c"})
	parent := t.TempDir()
	dest := filepath.Join(parent, "a", "out")
	if _, err := fetch.Extract(context.Background(), archive(t, data), dest); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"up.txt": "a", "abs/root.txt": "b", "back.txt": "c"}
	if got := tree(t, dest); !maps.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if got := tree(t, parent); len(got) != len(want) {
		t.Errorf("written outside the destination: %q", got)
	}
}

func TestExtractLinks(t *testing.T) {
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret"), []byte("secret"))
	data := makeZip(t,
		member{name: "song/song.ogg", data: "real.ogg", link: true},
		member{name: "song/real.ogg", data: "AUDIO"},
		member{name: "up", data: "..", link: true},
		member{name: "song/above", data: "../../secret", link: true},
		member{name: "abs", data: outside, link: true},
		member{name: "abs/through.txt", data: "through"},
	)
	got, _, err := extract(t, archive(t, data))
	want := map[string]string{"song/real.ogg": "AUDIO", "song/song.ogg": "AUDIO", "abs/through.txt": "through"}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("got %q, error %v", got, err)
	}
	if left, err := os.ReadDir(outside); err != nil || len(left) != 1 {
		t.Errorf("written through a link: %v %v", left, err)
	}
}

func TestExtractDecodesLegacyNames(t *testing.T) {
	if platform.IsWindows {
		t.Skip("depends on the code page of the system")
	}
	// "é" in code page 437.
	got, _, err := extract(t, archive(t, makeZip(t, member{name: "caf\x82.ini", data: "x"})))
	if want := map[string]string{"café.ini": "x"}; err != nil || !maps.Equal(got, want) {
		t.Errorf("got %q, error %v", got, err)
	}
}

func TestExtractCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := fetch.Extract(ctx, archive(t, makeZip(t, member{name: "song.ini", data: "x"})), t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

// What an archive and its files are called says nothing about its damage.
func TestExtractIgnoresPhrasesInNames(t *testing.T) {
	const phrases = "Unexpected end of, headers error, wrong password, crc failed, data error"
	named := func(t *testing.T, data []byte) string {
		return write(t, filepath.Join(t.TempDir(), phrases+".zip"), data)
	}
	damaged := func(t *testing.T) string {
		data := makeZip(t, member{name: "notes.chart", data: "n"}, member{name: phrases + ".mp4", data: "VIDEO-"})
		data[bytes.Index(data, []byte("VIDEO-"))] ^= 0xff
		return named(t, data)
	}
	got, skipped, err := extract(t, damaged(t))
	if err != nil || !slices.Equal(skipped, []string{phrases + ".mp4"}) || !maps.Equal(got, map[string]string{"notes.chart": "n"}) {
		t.Errorf("damaged video: got %q, skipped %q, error %v", got, skipped, err)
	}
	if _, _, err := extract(t, named(t, []byte("<!DOCTYPE html><html></html>"))); !errors.Is(err, fetch.ErrNotArchive) {
		t.Errorf("web page: %v", err)
	}
}

func TestExtractNamesSkippedFilesOnce(t *testing.T) {
	data := makeZip(t, member{name: "a/video.mp4", data: "VIDEO-a"}, member{name: "b/video.mp4", data: "VIDEO-b"}, member{name: "notes.chart", data: "n"})
	for _, marker := range []string{"VIDEO-a", "VIDEO-b"} {
		data[bytes.Index(data, []byte(marker))] ^= 0xff
	}
	got, skipped, err := extract(t, archive(t, data))
	if err != nil || !slices.Equal(skipped, []string{"video.mp4"}) || !maps.Equal(got, map[string]string{"notes.chart": "n"}) {
		t.Errorf("got %q, skipped %q, error %v", got, skipped, err)
	}
}
