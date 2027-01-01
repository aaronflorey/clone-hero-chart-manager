// Package chart reads and writes the notes of a song, from notes.chart and
// notes.mid files, in one model the editor works on.
//
// A file keeps what the model does not describe: writing regenerates only the
// parts marked as changed and leaves the rest as it was read.
package chart

import (
	"cmp"
	"slices"
)

// Instrument is a playable part.
type Instrument int

// The instruments.
const (
	Guitar Instrument = iota
	Bass
	Rhythm
	CoopGuitar
	Keys
	Drums
	GHLGuitar
	GHLBass
	Vocals
)

var instrumentNames = [...]string{
	"Guitar", "Bass", "Rhythm", "Co-op Guitar", "Keys", "Drums", "6-Fret Guitar", "6-Fret Bass", "Vocals",
}

// Instruments lists the instruments in menu order.
var Instruments = []Instrument{Guitar, Bass, Rhythm, CoopGuitar, Keys, Drums, GHLGuitar, GHLBass, Vocals}

func (i Instrument) String() string { return instrumentNames[i] }

// GHL reports whether the instrument has six frets.
func (i Instrument) GHL() bool { return i == GHLGuitar || i == GHLBass }

// Fretted reports whether the instrument is played on five or six frets, and so
// has HOPOs, taps and open notes.
func (i Instrument) Fretted() bool { return i != Drums && i != Vocals }

// Difficulty is Easy to Expert.
type Difficulty int

// The difficulties.
const (
	Easy Difficulty = iota
	Medium
	Hard
	Expert
)

var difficultyNames = [...]string{"Easy", "Medium", "Hard", "Expert"}

func (d Difficulty) String() string { return difficultyNames[d] }

// Lanes. On five frets they are green to orange, on six frets three white and
// then three black buttons, and on drums the kick and then the pads.
const (
	LaneKick = 0
	// LaneOpen is a strum without a fret.
	LaneOpen = 7
)

// Force overrides whether a note is a HOPO.
type Force uint8

// The force states. ForceAuto leaves it to the distance between the notes.
const (
	ForceAuto Force = iota
	ForceHOPO
	ForceStrum
)

// Note is one gem. Force and Tap hold for every note at the same tick.
type Note struct {
	Tick   int64
	Length int64
	Lane   int
	Force  Force
	Tap    bool
	// The rest are for drums. Cymbal tells a cymbal from a tom, and DoubleKick
	// marks the Expert+ kick.
	Cymbal     bool
	Accent     bool
	Ghost      bool
	DoubleKick bool
	// Lyric is the syllable of a vocal note.
	Lyric string
}

// Span is a stretch of the song, as a star power phrase or a solo.
type Span struct {
	Tick   int64
	Length int64
}

// End is the tick right after the span.
func (s Span) End() int64 { return s.Tick + s.Length }

// Track is the notes of one instrument at one difficulty.
type Track struct {
	Notes     []Note
	StarPower []Span
	Solos     []Span
}

// Empty reports whether the track holds nothing.
func (t *Track) Empty() bool {
	return len(t.Notes) == 0 && len(t.StarPower) == 0 && len(t.Solos) == 0
}

// TrackID names a track.
type TrackID struct {
	Instrument Instrument
	Difficulty Difficulty
}

// VocalTrack is the singing. The Lane of its notes is the pitch, a MIDI note
// number from 36 to 84. A notes.chart has only the lyrics, so Lane and Length
// are 0 there.
type VocalTrack struct {
	Notes   []Note
	Phrases []Span
}

// Tempo is a tempo change, in thousandths of a beat per minute as notes.chart
// writes it.
type Tempo struct {
	Tick     int64
	MilliBPM int64
}

// TimeSig is a time signature change. Den is a power of two.
type TimeSig struct {
	Tick int64
	Num  int
	Den  int
}

// Section is a named practice section.
type Section struct {
	Tick int64
	Name string
}

// Format is the kind of notes file.
type Format int

// The formats.
const (
	FormatChart Format = iota
	FormatMIDI
)

// FileName is the name games look for.
func (f Format) FileName() string {
	if f == FormatMIDI {
		return "notes.mid"
	}
	return "notes.chart"
}

// Dirty says which parts of a song were changed since it was read.
type Dirty struct {
	Sync     bool
	Sections bool
	Vocals   bool
	Tracks   map[TrackID]bool
}

// Any reports whether anything changed.
func (d *Dirty) Any() bool { return d.Sync || d.Sections || d.Vocals || len(d.Tracks) > 0 }

// Song is the content of a notes file.
type Song struct {
	Format Format
	// Resolution is the ticks per quarter note.
	Resolution int64
	// HOPOThreshold is the largest gap in ticks that still makes a HOPO.
	HOPOThreshold int64
	// Offset is the delay of the audio in seconds that the file itself gives.
	Offset   float64
	Tempos   []Tempo
	TimeSigs []TimeSig
	Sections []Section
	Tracks   map[TrackID]*Track
	Vocals   VocalTrack
	Dirty    Dirty

	options Options
	chart   *chartSource
	midi    *midiSource
}

// Options are the values of song.ini that change how notes are read.
type Options struct {
	// HOPOFrequency overrides the HOPO threshold, in ticks. 0 keeps the default.
	HOPOFrequency int64
	// EighthNoteHOPO makes eighth notes HOPOs.
	EighthNoteHOPO bool
	// MultiplierNote is 103 in old charts that mark star power with it.
	MultiplierNote int
}

// New is an empty notes.chart at 120 beats per minute.
func New(name string) *Song {
	const resolution = 192
	s := &Song{
		Format:     FormatChart,
		Resolution: resolution,
		Tempos:     []Tempo{{0, 120_000}},
		TimeSigs:   []TimeSig{{0, 4, 4}},
		Tracks:     map[TrackID]*Track{},
		chart:      newChartSource(name, resolution),
	}
	s.HOPOThreshold = hopoThreshold(FormatChart, resolution, Options{})
	s.Dirty.Sync = true
	return s
}

func hopoThreshold(f Format, resolution int64, o Options) int64 {
	switch {
	case o.HOPOFrequency > 0:
		return o.HOPOFrequency
	case o.EighthNoteHOPO:
		return resolution/2 + 1
	case f == FormatMIDI:
		return resolution/3 + 1
	}
	return resolution * 65 / 192
}

// Track returns a track, making an empty one if the song has none.
func (s *Song) Track(id TrackID) *Track {
	t := s.Tracks[id]
	if t == nil {
		t = &Track{}
		s.Tracks[id] = t
	}
	return t
}

// Has reports whether a track has notes.
func (s *Song) Has(id TrackID) bool {
	t := s.Tracks[id]
	return t != nil && len(t.Notes) > 0
}

// Touch marks a track as changed. A MIDI file keeps one star power and solo
// list, and one drum tom marker list, for all difficulties of an instrument.
func (s *Song) Touch(id TrackID) {
	if s.Dirty.Tracks == nil {
		s.Dirty.Tracks = map[TrackID]bool{}
	}
	s.Dirty.Tracks[id] = true
}

// SortNotes orders notes by tick and then lane, which everything here expects.
func SortNotes(notes []Note) {
	slices.SortStableFunc(notes, func(a, b Note) int {
		return cmp.Or(cmp.Compare(a.Tick, b.Tick), cmp.Compare(a.Lane, b.Lane))
	})
}

func sortSpans(spans []Span) {
	slices.SortStableFunc(spans, func(a, b Span) int { return cmp.Compare(a.Tick, b.Tick) })
}

// NaturalHOPO reports, for each note of a sorted fretted track, whether it is a
// HOPO before any forcing: a single note close after a different one. A note
// that the chord before it already held is strummed.
func NaturalHOPO(notes []Note, threshold int64) []bool {
	out := make([]bool, len(notes))
	prevTick, prevMask := int64(-1), 0
	for i := 0; i < len(notes); {
		tick, mask, j := notes[i].Tick, 0, i
		for ; j < len(notes) && notes[j].Tick == tick; j++ {
			mask |= 1 << notes[j].Lane
		}
		single := mask&(mask-1) == 0
		if single && prevTick >= 0 && tick-prevTick <= threshold && mask != prevMask && prevMask&mask == 0 {
			out[i] = true
		}
		prevTick, prevMask, i = tick, mask, j
	}
	return out
}

// HOPOs reports, for each note of a sorted fretted track, whether it plays as a
// HOPO. Taps are not.
func HOPOs(notes []Note, threshold int64) []bool {
	out := NaturalHOPO(notes, threshold)
	for i, n := range notes {
		switch {
		case n.Tap:
			out[i] = false
		case n.Force == ForceHOPO:
			out[i] = true
		case n.Force == ForceStrum:
			out[i] = false
		}
	}
	return out
}
