package chartlevels_test

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chartlevels"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

func TestChart(t *testing.T) {
	got := chartlevels.Chart([]byte("[ExpertDoubleBass]\r\n{\r\n 0 = N 0 0\r\n}\r\n" +
		"[EasySingle]\n{\n 0 = S 2 0\n}\n[HardFoo]\n{\n0 = N 1 0\n}\n[Events]\n{\n1 = E \"lyric la\"\n}\n"))
	if got != (chartlevels.Content{Levels: "hx", Insts: "bv"}) {
		t.Errorf("got %+v", got)
	}
}

// midi builds a file whose tracks all claim a wrong length, as some charts do.
func midi(declared uint16, tracks ...[]byte) []byte {
	out := append([]byte("MThd"), 0, 0, 0, 6, 0, 1)
	out = binary.BigEndian.AppendUint16(out, declared)
	out = append(out, 1, 0xe0)
	for _, t := range tracks {
		out = append(append(out, 'M', 'T', 'r', 'k', 0, 0, 0, 1), t...)
	}
	return out
}

func named(name string, events ...byte) []byte {
	out := append([]byte{0, 0xff, 3, byte(len(name))}, name...)
	return append(out, events...)
}

func TestMIDI(t *testing.T) {
	// The second note relies on running status across a text event.
	guitar := named("PART GUITAR", 0, 0x90, 60, 100, 0, 0xff, 1, 1, 'x', 0, 96, 100)
	bass := named("PART BASS", 0, 0x90, 72, 100)
	data := midi(2, guitar, bass, named("PART DRUMS", 0, 0x90, 84, 100))

	for name, tc := range map[string]struct {
		data []byte
		want chartlevels.Content
	}{
		"only declared tracks": {data, chartlevels.Content{Levels: "emx", Insts: "gb"}},
		"cut inside a note":    {data[:len(data)-len(bass)-30], chartlevels.Content{Levels: "ex", Insts: "g"}},
		"cut after a status":   {midi(1, named("PART BASS", 0, 0x90)), chartlevels.Content{}},
		"not midi":             {[]byte("RIFF0000000000"), chartlevels.Content{}},
	} {
		if got := chartlevels.MIDI(tc.data); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
}

func TestCacheAndMask(t *testing.T) {
	song, data := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(song, "notes.chart"), []byte("[ExpertDrums]{0 = N 0 0}"), 0o666); err != nil {
		t.Fatal(err)
	}
	cache := chartlevels.NewCache(data)
	found, ok := cache.Content(song)
	cache.Flush()
	again, okAgain := chartlevels.NewCache(data).Content(song)
	if !ok || !okAgain || found != again || found.Insts != "d" {
		t.Fatalf("content %+v, cached %+v", found, again)
	}

	one := 1
	d := model.InstrumentDifficulties{Guitar: &one}
	if got := chartlevels.MaskDifficulties(d, found.Insts, []string{"drums"}); got.Guitar != nil || got.Drums == nil || *got.Drums != 0 {
		t.Errorf("masked %+v", got)
	}
	if got := chartlevels.MaskDifficulties(d, "", nil); got.Guitar == nil {
		t.Error("unknown instruments must keep song.ini")
	}
}
