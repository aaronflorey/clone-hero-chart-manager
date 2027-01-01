package editor

import (
	"slices"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chart"
)

var frets = []int{0, 1, 2, 3, 4}

func newEditor(notes ...chart.Note) *Editor {
	e := New(chart.New("test"))
	for _, n := range notes {
		e.Add(n)
	}
	e.Select(nil, false)
	return e
}

func reload(t *testing.T, e *Editor) *chart.Song {
	t.Helper()
	data, err := e.Song.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	s, err := chart.Parse(data, chart.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAddUndoRedo(t *testing.T) {
	e := newEditor()
	e.Add(chart.Note{Tick: 192, Lane: 1})
	e.Add(chart.Note{Tick: 192, Lane: 2})
	if !e.Modified() || len(e.Notes()) != 2 {
		t.Fatal(e.Notes())
	}
	e.Undo()
	e.Undo()
	if e.Modified() || len(e.Notes()) != 0 {
		t.Error("undo did not return to the saved state")
	}
	e.Redo()
	e.Redo()
	if len(e.Notes()) != 2 || e.CanRedo() {
		t.Error("redo", e.Notes())
	}
	// Undone notes do not come back on saving.
	e.Undo()
	if got := reload(t, e).Tracks[e.Track].Notes; len(got) != 1 {
		t.Error("saved", got)
	}
}

func TestOpenStandsAlone(t *testing.T) {
	e := newEditor(chart.Note{Lane: 0}, chart.Note{Lane: 1}, chart.Note{Lane: chart.LaneOpen})
	if n := e.Notes(); len(n) != 1 || n[0].Lane != chart.LaneOpen {
		t.Error(n)
	}
}

func TestMoveStopsAtEdges(t *testing.T) {
	e := newEditor(chart.Note{Tick: 96, Lane: 3}, chart.Note{Tick: 192, Lane: 4})
	e.SelectAll()
	e.Move(-500, 3, frets)
	want := []chart.Note{{Tick: 0, Lane: 3}, {Tick: 96, Lane: 4}}
	if !slices.Equal(e.Notes(), want) || e.SelectionSize() != 2 {
		t.Error(e.Notes())
	}
}

func TestStretchStopsAtNextNote(t *testing.T) {
	e := newEditor(chart.Note{Tick: 0, Lane: 0}, chart.Note{Tick: 192, Lane: 0})
	e.Select([]Key{{0, 0}}, false)
	e.Stretch(1000)
	if n := e.Notes()[0]; n.Length != 192 {
		t.Error(n)
	}
	e.Stretch(-1000)
	if n := e.Notes()[0]; n.Length != 0 {
		t.Error(n)
	}
}

func TestCopyPaste(t *testing.T) {
	e := newEditor(chart.Note{Tick: 0, Lane: 0}, chart.Note{Tick: 96, Lane: 1, Length: 48})
	e.SelectAll()
	e.Copy()
	e.Paste(768)
	want := []chart.Note{{Tick: 768, Lane: 0}, {Tick: 864, Lane: 1, Length: 48}}
	if got := e.Selection(); !slices.Equal(got, want) || len(e.Notes()) != 4 {
		t.Error(got, e.Notes())
	}
}

func TestMarks(t *testing.T) {
	e := newEditor(chart.Note{Tick: 0, Lane: 0}, chart.Note{Tick: 96, Lane: 1})
	e.SelectAll()
	e.TogglePhrase()
	e.ToggleSolo()
	e.ToggleTap()
	e.SetTempo(768, 90)
	e.SetTimeSig(768, 7, 8)
	e.SetSection(0, "Intro")
	s := reload(t, e)
	track := s.Tracks[e.Track]
	if len(track.StarPower) != 1 || len(track.Solos) != 1 || !track.Notes[0].Tap ||
		len(s.Tempos) != 2 || s.TimeSigs[1].Den != 8 || s.Sections[0].Name != "Intro" {
		t.Errorf("%+v %+v", track, s)
	}
	e.TogglePhrase()
	e.RemoveSync(768)
	e.SetSection(0, "")
	s = reload(t, e)
	if len(s.Tracks[e.Track].StarPower) != 0 || len(s.Tempos) != 1 || len(s.Sections) != 0 {
		t.Errorf("after removal: %+v", s)
	}
}

// A MIDI file has one list of star power and toms for all difficulties.
func TestMIDISharesMarks(t *testing.T) {
	midi, err := chart.Parse([]byte("MThd\x00\x00\x00\x06\x00\x01\x00\x01\x01\xe0MTrk\x00\x00\x00\x04\x00\xff\x2f\x00"), chart.Options{})
	if err != nil {
		t.Fatal(err)
	}
	e := New(midi)
	expert := chart.TrackID{Instrument: chart.Drums, Difficulty: chart.Expert}
	hard := chart.TrackID{Instrument: chart.Drums, Difficulty: chart.Hard}
	for _, id := range []chart.TrackID{hard, expert} {
		e.SetTrack(id)
		e.Add(chart.Note{Tick: 0, Lane: 2, Cymbal: true})
	}
	e.SelectAll()
	e.ToggleCymbal()
	e.TogglePhrase()
	s := reload(t, e)
	for _, id := range []chart.TrackID{hard, expert} {
		tr := s.Tracks[id]
		if tr == nil || len(tr.StarPower) != 1 || tr.Notes[0].Cymbal {
			t.Errorf("%v: %+v", id.Difficulty, tr)
		}
	}
	e.TogglePhrase()
	if s = reload(t, e); len(s.Tracks[hard].StarPower) != 0 {
		t.Error("star power stayed on another difficulty")
	}
}

func TestVocals(t *testing.T) {
	e := newEditor()
	e.SetTrack(chart.TrackID{Instrument: chart.Vocals, Difficulty: chart.Expert})
	e.Add(chart.Note{Tick: 0, Lyric: "la"})
	e.SetLyric("lo")
	e.TogglePhrase()
	s := reload(t, e)
	if len(s.Vocals.Notes) != 1 || s.Vocals.Notes[0].Lyric != "lo" || len(s.Vocals.Phrases) != 1 {
		t.Errorf("%+v", s.Vocals)
	}
}

// Notes moved or pasted onto a track become ones it can hold.
func TestPlacedNotesFit(t *testing.T) {
	e := newEditor(chart.Note{Tick: 0, Lane: 0}, chart.Note{Tick: 192, Lane: chart.LaneOpen})
	e.Select([]Key{{0, 0}}, false)
	e.Copy()
	e.Paste(192)
	if got := e.Notes(); len(got) != 2 || got[1] != (chart.Note{Tick: 192, Lane: 0}) {
		t.Error("a fret pasted on an open note:", got)
	}
	e.Select([]Key{{0, 0}}, false)
	e.Move(192, 5, []int{0, 1, 2, 3, 4, chart.LaneOpen})
	if got := e.Notes(); len(got) != 1 || got[0].Lane != chart.LaneOpen {
		t.Error("an open note moved onto a fret:", got)
	}
	midi, err := chart.Parse([]byte("MThd\x00\x00\x00\x06\x00\x01\x00\x01\x01\xe0MTrk\x00\x00\x00\x04\x00\xff\x2f\x00"), chart.Options{})
	if err != nil {
		t.Fatal(err)
	}
	e.Song = midi
	e.SetTrack(chart.TrackID{Instrument: chart.Vocals, Difficulty: chart.Expert})
	e.Paste(0)
	if got := e.Notes(); len(got) != 0 {
		t.Error("a fret became a vocal note:", got)
	}
}
