package chart

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const sample = "[Song]\r\n{\r\n  Name = \"Sample\"\r\n  Offset = 0.5\r\n  Resolution = 192\r\n}\r\n" +
	"[SyncTrack]\r\n{\r\n  0 = TS 4\r\n  0 = B 120000\r\n  768 = TS 3 3\r\n  768 = A 4000000\r\n  768 = B 140000\r\n}\r\n" +
	"[Events]\r\n{\r\n  0 = E \"section Intro\"\r\n  10 = E \"music_start\"\r\n  192 = E \"phrase_start\"\r\n" +
	"  192 = E \"lyric Hel-\"\r\n  240 = E \"lyric lo\"\r\n  384 = E \"phrase_end\"\r\n}\r\n" +
	"[ExpertSingle]\r\n{\r\n  0 = N 0 0\r\n  48 = N 1 0\r\n  96 = N 2 96\r\n  96 = N 5 0\r\n  192 = N 7 0\r\n" +
	"  384 = N 3 0\r\n  384 = N 6 0\r\n  384 = S 2 200\r\n  384 = S 64 100\r\n  384 = E solo\r\n" +
	"  480 = N 4 0\r\n  480 = N 0 0\r\n  480 = E soloend\r\n  490 = E custom_event\r\n}\r\n" +
	"[ExpertDrums]\r\n{\r\n  0 = N 0 0\r\n  0 = N 32 0\r\n  96 = N 2 0\r\n  96 = N 66 0\r\n  96 = N 35 0\r\n" +
	"  192 = N 1 0\r\n  192 = N 40 0\r\n  288 = N 4 0\r\n  288 = S 64 96\r\n}\r\n" +
	"[Unknown]\r\n{\r\n  keep = me\r\n}\r\n"

func parse(t *testing.T, data []byte) *Song {
	t.Helper()
	s, err := Parse(data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func encode(t *testing.T, s *Song) []byte {
	t.Helper()
	data, err := s.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func touchAll(s *Song) {
	s.Dirty.Sync, s.Dirty.Sections, s.Dirty.Vocals = true, true, true
	for id := range s.Tracks {
		s.Touch(id)
	}
}

// content is the part of a song the model describes.
func content(s *Song) any {
	tracks := map[TrackID]Track{}
	for id, t := range s.Tracks {
		if !t.Empty() {
			tracks[id] = *t
		}
	}
	return []any{s.Resolution, s.Tempos, s.TimeSigs, s.Sections, s.Vocals, tracks}
}

func TestParseChart(t *testing.T) {
	s := parse(t, []byte(sample))
	if s.Offset != 0.5 || s.Resolution != 192 || len(s.Tempos) != 2 || s.TimeSigs[1] != (TimeSig{768, 3, 8}) {
		t.Errorf("header: %+v %+v %+v", s.Offset, s.Tempos, s.TimeSigs)
	}
	guitar := s.Tracks[TrackID{Guitar, Expert}]
	want := []Note{
		{Tick: 0, Lane: 0},
		{Tick: 48, Lane: 1},
		// The force flag turns the natural HOPO into a strum.
		{Tick: 96, Length: 96, Lane: 2, Force: ForceStrum},
		{Tick: 192, Lane: LaneOpen},
		{Tick: 384, Lane: 3, Tap: true},
		{Tick: 480, Lane: 0},
		{Tick: 480, Lane: 4},
	}
	if !slices.Equal(guitar.Notes, want) {
		t.Errorf("guitar notes:\n%+v\nwant\n%+v", guitar.Notes, want)
	}
	if !slices.Equal(guitar.StarPower, []Span{{384, 200}}) || !slices.Equal(guitar.Solos, []Span{{384, 97}}) {
		t.Errorf("spans: %+v %+v", guitar.StarPower, guitar.Solos)
	}
	drums := s.Tracks[TrackID{Drums, Expert}]
	wantDrums := []Note{
		{Tick: 0, Lane: 0},
		{Tick: 0, Lane: 0, DoubleKick: true},
		{Tick: 96, Lane: 2, Cymbal: true, Accent: true},
		{Tick: 192, Lane: 1, Ghost: true},
		{Tick: 288, Lane: 4},
	}
	// Both kicks of a tick share a lane, and the first one wins.
	wantDrums = slices.Delete(wantDrums, 1, 2)
	if !slices.Equal(drums.Notes, wantDrums) {
		t.Errorf("drum notes: %+v", drums.Notes)
	}
}

func TestChartUnchanged(t *testing.T) {
	for _, text := range []string{sample, "\ufeff" + strings.ReplaceAll(sample, "\r\n", "\n")} {
		if got := encode(t, parse(t, []byte(text))); string(got) != text {
			t.Errorf("an untouched chart changed:\n%s", got)
		}
	}
}

func TestChartRewrite(t *testing.T) {
	s := parse(t, []byte(sample))
	touchAll(s)
	out := encode(t, s)
	again := parse(t, out)
	if !reflect.DeepEqual(content(s), content(again)) {
		t.Errorf("rewriting changed the song:\n%+v\n%+v\n%s", content(s), content(again), out)
	}
	for _, kept := range []string{`music_start`, "S 64 100", "S 64 96", "custom_event", "keep = me", `Name = "Sample"`} {
		if !bytes.Contains(out, []byte(kept)) {
			t.Errorf("lost %q:\n%s", kept, out)
		}
	}
	if bytes.Contains(out, []byte("A 4000000")) {
		t.Error("an anchor survived a changed tempo map")
	}
}

func TestNewChart(t *testing.T) {
	s := New(`A "quoted" name`)
	id := TrackID{Bass, Hard}
	s.Track(id).Notes = []Note{{Tick: 192, Lane: 2, Force: ForceHOPO, Length: 48}}
	s.Sections = []Section{{0, "Verse"}}
	s.Dirty.Sections = true
	s.Touch(id)
	again := parse(t, encode(t, s))
	if !reflect.DeepEqual(content(s), content(again)) {
		t.Errorf("got %+v, want %+v", content(again), content(s))
	}
}

// midiFile builds a file from tracks of named events.
func midiFile(tracks ...*midiTrack) []byte {
	src := &midiSource{format: 1, tracks: tracks}
	return src.encode(480)
}

func newTrack(name string, add ...pending) *midiTrack {
	t := &midiTrack{}
	t.merge(func(midiEvent) bool { return false }, append(add, metaEvent(0, 0x03, []byte(name), -1)))
	return t
}

func sampleMIDI() []byte {
	note := func(tick, length int64, key int, velocity byte) []pending {
		return noteEvents(tick, length, key, velocity, rankNote)
	}
	sync := newTrack("song",
		metaEvent(0, 0x51, []byte{0x07, 0xa1, 0x20}, rankText),
		metaEvent(0, 0x58, []byte{4, 2, 24, 8}, rankText))
	guitar := newTrack("PART GUITAR", slices.Concat(
		note(0, 1, 96, 100), note(120, 240, 97, 100), note(120, 1, 101, 100),
		note(480, 1, 96, 100), note(480, 1, 104, 100), note(960, 1, 96, 100),
		phaseShiftEvents(960, 1, int(Expert), sysexOpen),
		note(1440, 1, 98, 100), note(1440, 1, 102, 100),
		note(0, 960, 116, 100), note(960, 481, 103, 100), note(0, 100, 40, 100), note(0, 1, 60, 100),
	)...)
	drums := newTrack("PART DRUMS", slices.Concat(
		[]pending{metaEvent(0, 0x01, []byte("[ENABLE_CHART_DYNAMICS]"), rankText)},
		note(0, 1, 96, 100), note(0, 1, 95, 100), note(120, 1, 98, 127), note(240, 1, 99, 1),
		note(240, 1, 111, 100), note(360, 1, 100, 100), note(0, 960, 120, 100),
	)...)
	vocals := newTrack("PART VOCALS", slices.Concat(
		note(0, 960, 105, 100), note(120, 120, 60, 100),
		[]pending{metaEvent(120, 0x05, []byte("la"), rankText), metaEvent(0, 0x01, []byte("[idle]"), rankText)},
	)...)
	events := newTrack("EVENTS",
		metaEvent(0, 0x01, []byte("[section Intro]"), rankText),
		metaEvent(0, 0x01, []byte("[crowd_noclap]"), rankText))
	return midiFile(sync, guitar, drums, vocals, events)
}

func TestParseMIDI(t *testing.T) {
	s := parse(t, sampleMIDI())
	if s.Resolution != 480 || s.Tempos[0].MilliBPM != 120_000 || s.TimeSigs[0] != (TimeSig{0, 4, 4}) {
		t.Errorf("sync: %+v %+v %+v", s.Resolution, s.Tempos, s.TimeSigs)
	}
	want := []Note{
		{Tick: 0, Lane: 0},
		{Tick: 120, Length: 240, Lane: 1, Force: ForceHOPO},
		{Tick: 480, Lane: 0, Tap: true},
		{Tick: 960, Lane: LaneOpen},
		{Tick: 1440, Lane: 2, Force: ForceStrum},
	}
	if got := s.Tracks[TrackID{Guitar, Expert}].Notes; !slices.Equal(got, want) {
		t.Errorf("guitar:\n%+v\nwant\n%+v", got, want)
	}
	wantDrums := []Note{
		{Tick: 0, Lane: 0, DoubleKick: true},
		{Tick: 0, Lane: 0},
		{Tick: 120, Lane: 2, Cymbal: true, Accent: true},
		{Tick: 240, Lane: 3, Ghost: true},
		{Tick: 360, Lane: 4, Cymbal: true},
	}
	got := slices.Clone(s.Tracks[TrackID{Drums, Expert}].Notes)
	if len(got) != len(wantDrums) || !slices.Equal(got[2:], wantDrums[2:]) {
		t.Errorf("drums: %+v", got)
	}
	if !slices.Equal(s.Vocals.Notes, []Note{{Tick: 120, Length: 120, Lane: 60, Lyric: "la"}}) || len(s.Vocals.Phrases) != 1 {
		t.Errorf("vocals: %+v", s.Vocals)
	}
	if !slices.Equal(s.Sections, []Section{{0, "Intro"}}) {
		t.Errorf("sections: %+v", s.Sections)
	}
}

func TestMIDIRewrite(t *testing.T) {
	data := sampleMIDI()
	if got := encode(t, parse(t, data)); !bytes.Equal(got, data) {
		t.Error("an untouched MIDI file changed")
	}
	s := parse(t, data)
	touchAll(s)
	out := encode(t, s)
	again := parse(t, out)
	if !reflect.DeepEqual(content(s), content(again)) {
		t.Errorf("rewriting changed the song:\n%+v\n%+v", content(s), content(again))
	}
	// What the model does not describe stays: animation notes, activation
	// fills and text events.
	guitar := again.midi.tracks[1]
	if !slices.ContainsFunc(guitar.notes(), func(n midiNote) bool { return n.key == 40 }) {
		t.Error("lost the animation note")
	}
	if !slices.ContainsFunc(again.midi.tracks[2].notes(), func(n midiNote) bool { return n.key == 120 }) {
		t.Error("lost the activation fill")
	}
	if !again.midi.tracks[3].hasText("idle") || !again.midi.tracks[4].hasText("crowd_noclap") {
		t.Error("lost a text event")
	}
}

// TestRealCharts reads and rewrites every chart below CHART_CORPUS, to check
// the parsers against files from the wild.
func TestRealCharts(t *testing.T) {
	root := os.Getenv("CHART_CORPUS")
	if root == "" {
		t.Skip("CHART_CORPUS is not set")
	}
	count := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "notes.chart" && d.Name() != "notes.mid" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		opts := ReadSongIni(filepath.Dir(path)).Options
		s, err := Parse(data, opts)
		if err != nil {
			t.Logf("%s: %v", path, err)
			return nil
		}
		count++
		touchAll(s)
		out, err := s.Bytes()
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		again, err := Parse(out, opts)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		for id, track := range s.Tracks {
			other := again.Track(id)
			if !slices.Equal(track.Notes, other.Notes) {
				t.Errorf("%s: %v %v notes differ (%d, %d)", path, id.Difficulty, id.Instrument, len(track.Notes), len(other.Notes))
			}
		}
		if !slices.Equal(s.Vocals.Notes, again.Vocals.Notes) || !slices.Equal(s.Sections, again.Sections) || !slices.Equal(s.Tempos, again.Tempos) {
			t.Errorf("%s: vocals, sections or tempos differ", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d charts", count)
}

func TestTiming(t *testing.T) {
	s := parse(t, []byte(sample))
	timing := NewTiming(s)
	for tick, want := range map[float64]float64{0: 0, 192: 0.5, 768: 2, 960: 2 + 60.0/140} {
		if got := timing.Seconds(tick); math.Abs(got-want) > 1e-9 {
			t.Errorf("Seconds(%v) = %v, want %v", tick, got, want)
		}
		if got := timing.Tick(want); math.Abs(got-tick) > 1e-6 {
			t.Errorf("Tick(%v) = %v, want %v", want, got, tick)
		}
	}
	var measures []int64
	for _, line := range Lines(s, 0, 1600) {
		if line.Measure > 0 {
			measures = append(measures, line.Tick)
		}
	}
	if want := []int64{0, 768, 1056, 1344}; !slices.Equal(measures, want) {
		t.Errorf("measures at %v, want %v", measures, want)
	}
	// A range starting late numbers its measures as the whole song does.
	if first := Lines(s, 1056, 1056); len(first) != 1 || first[0].Measure != 3 {
		t.Errorf("late range: %+v", first)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(sample))
	f.Add(sampleMIDI())
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := Parse(data, Options{})
		if err != nil {
			return
		}
		touchAll(s)
		if _, err := s.Bytes(); err != nil {
			t.Fatal(err)
		}
	})
}
