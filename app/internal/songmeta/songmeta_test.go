package songmeta_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songmeta"
)

func folder(t *testing.T, ini string) string {
	t.Helper()
	dir := t.TempDir()
	if ini != "" {
		if err := os.WriteFile(filepath.Join(dir, "song.ini"), []byte(ini), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestWriteMetaKeepsTheRest(t *testing.T) {
	value := func(s string) *string { return &s }
	for name, tc := range map[string]struct{ before, after string }{
		"replace in place and add below the header": {
			"\ufeff[song]\r\n; note\r\n  Name  =Old\r\nloading_phrase = $1\r\n",
			"\ufeff[song]\r\ncharter = C\r\n; note\r\n  Name  = New $1 line\r\nloading_phrase = $1\r\n",
		},
		"missing file": {"", "[Song]\ncharter = C\nname = New $1 line\n"},
		"no header":    {"a=b", "[Song]\ncharter = C\nname = New $1 line\na=b"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := folder(t, tc.before)
			if err := songmeta.WriteMeta(dir, model.SongMeta{Name: value("New $1\r\nline "), Charter: value("C")}); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(dir, "song.ini"))
			if err != nil || string(got) != tc.after {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}
}

func TestReadInfo(t *testing.T) {
	info, unrated, ok := songmeta.ReadInfo(folder(t,
		"[song]\rNAME = N\rfrets=F\ryear = 1999 remaster\rsong_length=183500\rdiff_guitar=9\rdiff_bass=-1\rdiff_drums=0\rdiff_drums_real=2\r"))
	if !ok {
		t.Fatal("not read")
	}
	d := info.Difficulties
	if info.Title != "N" || info.Charter != "F" || *info.Year != 1999 || *info.LengthSeconds != 184 ||
		*d.Guitar != 6 || d.Bass != nil || *d.Drums != 2 {
		t.Errorf("got %+v", info)
	}
	if len(unrated) != 2 || unrated[0] != "vocals" || unrated[1] != "keys" {
		t.Errorf("unrated %v", unrated)
	}
}
