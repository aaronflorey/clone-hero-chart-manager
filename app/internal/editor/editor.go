// Package editor is the editing of a chart: the selection, the operations on
// notes and the tempo map, and undo. It knows nothing of how it is shown.
package editor

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chart"
)

// Key names a note of the current track.
type Key struct {
	Tick int64
	Lane int
}

func keyOf(n chart.Note) Key { return Key{n.Tick, n.Lane} }

// state is what undo restores. Its slices and tracks are never changed in
// place, so a state is cheap to keep.
type state struct {
	tempos   []chart.Tempo
	timeSigs []chart.TimeSig
	sections []chart.Section
	vocals   chart.VocalTrack
	tracks   map[chart.TrackID]*chart.Track
	// revision tells states apart, to know whether there is anything to save.
	revision int
}

// maxUndo bounds the history.
const maxUndo = 500

// Editor edits a song. It is not safe for concurrent use.
type Editor struct {
	Song *chart.Song
	// Track is the track being edited.
	Track chart.TrackID

	selected map[Key]bool
	clip     []chart.Note

	undo, redo      []state
	revision, saved int
	last            int
	timing          *chart.Timing
}

// New edits a song, starting at its hardest charted track.
func New(song *chart.Song) *Editor {
	e := &Editor{Song: song, selected: map[Key]bool{}, Track: chart.TrackID{Instrument: chart.Guitar, Difficulty: chart.Expert}}
	for _, i := range chart.Instruments {
		if i == chart.Vocals {
			continue
		}
		for d := chart.Expert; d >= chart.Easy; d-- {
			if id := (chart.TrackID{Instrument: i, Difficulty: d}); song.Has(id) {
				e.Track = id
				return e
			}
		}
	}
	return e
}

// Timing is the tempo map as it is now.
func (e *Editor) Timing() *chart.Timing {
	if e.timing == nil {
		e.timing = chart.NewTiming(e.Song)
	}
	return e.timing
}

// Vocals reports whether the singing is being edited.
func (e *Editor) Vocals() bool { return e.Track.Instrument == chart.Vocals }

// Notes are the notes of the current track. They must not be changed.
func (e *Editor) Notes() []chart.Note {
	if e.Vocals() {
		return e.Song.Vocals.Notes
	}
	if t := e.Song.Tracks[e.Track]; t != nil {
		return t.Notes
	}
	return nil
}

// Phrases are the star power phrases of the current track, or the sung phrases.
func (e *Editor) Phrases() []chart.Span {
	if e.Vocals() {
		return e.Song.Vocals.Phrases
	}
	if t := e.Song.Tracks[e.Track]; t != nil {
		return t.StarPower
	}
	return nil
}

// Solos are the solos of the current track.
func (e *Editor) Solos() []chart.Span {
	if t := e.Song.Tracks[e.Track]; t != nil && !e.Vocals() {
		return t.Solos
	}
	return nil
}

// SetTrack switches to another track, dropping the selection.
func (e *Editor) SetTrack(id chart.TrackID) {
	if id == e.Track {
		return
	}
	e.Track = id
	clear(e.selected)
}

// Selected reports whether a note is selected.
func (e *Editor) Selected(n chart.Note) bool { return e.selected[keyOf(n)] }

// Selection lists the selected notes in order.
func (e *Editor) Selection() []chart.Note {
	var out []chart.Note
	for _, n := range e.Notes() {
		if e.Selected(n) {
			out = append(out, n)
		}
	}
	return out
}

// SelectionSize counts the selected notes.
func (e *Editor) SelectionSize() int { return len(e.selected) }

// Select changes the selection to the given notes, or adds them to it.
func (e *Editor) Select(keys []Key, add bool) {
	if !add {
		clear(e.selected)
	}
	for _, k := range keys {
		e.selected[k] = true
	}
}

// Deselect drops one note from the selection.
func (e *Editor) Deselect(k Key) { delete(e.selected, k) }

// SelectRange selects the notes of the ticks and lanes in a box.
func (e *Editor) SelectRange(from, to int64, lane func(int) bool, add bool) {
	if !add {
		clear(e.selected)
	}
	for _, n := range e.Notes() {
		if n.Tick >= from && n.Tick <= to && lane(n.Lane) {
			e.selected[keyOf(n)] = true
		}
	}
}

// SelectAll selects every note of the track.
func (e *Editor) SelectAll() {
	for _, n := range e.Notes() {
		e.selected[keyOf(n)] = true
	}
}

// Find returns the note at a key.
func (e *Editor) Find(k Key) (chart.Note, bool) {
	notes := e.Notes()
	for i := search(notes, k.Tick); i < len(notes) && notes[i].Tick == k.Tick; i++ {
		if notes[i].Lane == k.Lane {
			return notes[i], true
		}
	}
	return chart.Note{}, false
}

// search is the index of the first note at or after a tick.
func search(notes []chart.Note, tick int64) int {
	i, _ := slices.BinarySearchFunc(notes, tick, func(n chart.Note, tick int64) int {
		if n.Tick < tick {
			return -1
		}
		return 1
	})
	return i
}

func (e *Editor) snapshot() state {
	s := e.Song
	return state{s.Tempos, s.TimeSigs, s.Sections, s.Vocals, maps.Clone(s.Tracks), e.revision}
}

func (e *Editor) restore(st state) {
	s := e.Song
	// Everything that differs has to be written again.
	if !slices.Equal(s.Tempos, st.tempos) || !slices.Equal(s.TimeSigs, st.timeSigs) {
		s.Dirty.Sync = true
	}
	if !slices.Equal(s.Sections, st.sections) {
		s.Dirty.Sections = true
	}
	if !slices.Equal(s.Vocals.Notes, st.vocals.Notes) || !slices.Equal(s.Vocals.Phrases, st.vocals.Phrases) {
		s.Dirty.Vocals = true
	}
	for id, t := range st.tracks {
		if s.Tracks[id] != t {
			s.Touch(id)
		}
	}
	for id := range s.Tracks {
		if st.tracks[id] == nil {
			s.Touch(id)
		}
	}
	s.Tempos, s.TimeSigs, s.Sections, s.Vocals, s.Tracks = st.tempos, st.timeSigs, st.sections, st.vocals, maps.Clone(st.tracks)
	e.revision, e.timing = st.revision, nil
	clear(e.selected)
}

// commit records the state before a change, after the change was made.
func (e *Editor) commit(before state) {
	e.undo = append(e.undo, before)
	if len(e.undo) > maxUndo {
		e.undo = e.undo[1:]
	}
	e.redo = nil
	e.last++
	e.revision, e.timing = e.last, nil
}

// CanUndo and CanRedo tell whether there is history to walk.
func (e *Editor) CanUndo() bool { return len(e.undo) > 0 }

// CanRedo reports whether an undone change can be made again.
func (e *Editor) CanRedo() bool { return len(e.redo) > 0 }

// Undo takes back the last change.
func (e *Editor) Undo() {
	if n := len(e.undo); n > 0 {
		e.redo = append(e.redo, e.snapshot())
		e.restore(e.undo[n-1])
		e.undo = e.undo[:n-1]
	}
}

// Redo makes an undone change again.
func (e *Editor) Redo() {
	if n := len(e.redo); n > 0 {
		e.undo = append(e.undo, e.snapshot())
		e.restore(e.redo[n-1])
		e.redo = e.redo[:n-1]
	}
}

// Modified reports whether there are changes to save.
func (e *Editor) Modified() bool { return e.revision != e.saved }

// Revision changes with every change to the song.
func (e *Editor) Revision() int { return e.revision }

// Saved records that the song as it is now is on disk.
func (e *Editor) Saved() { e.saved = e.revision }

// cloneTrack is a copy of a track that can be changed in place.
func cloneTrack(t *chart.Track) *chart.Track {
	if t == nil {
		return &chart.Track{}
	}
	return &chart.Track{Notes: slices.Clone(t.Notes), StarPower: slices.Clone(t.StarPower), Solos: slices.Clone(t.Solos)}
}

// setNotes replaces the notes of the current track as one change.
func (e *Editor) setNotes(notes []chart.Note) {
	chart.SortNotes(notes)
	// One note per tick and lane: the one placed last wins.
	out := notes[:0]
	for _, n := range notes {
		if len(out) > 0 && keyOf(out[len(out)-1]) == keyOf(n) {
			out[len(out)-1] = n
			continue
		}
		out = append(out, n)
	}
	if slices.Equal(out, e.Notes()) {
		return
	}
	before := e.snapshot()
	if e.Vocals() {
		e.Song.Vocals.Notes = out
		e.Song.Dirty.Vocals = true
	} else {
		t := cloneTrack(e.Song.Tracks[e.Track])
		t.Notes = out
		e.shareSpans(t)
		e.Song.Tracks[e.Track] = t
		e.Song.Touch(e.Track)
		e.shareCymbals(t)
	}
	e.commit(before)
}

// siblings are the other difficulties of the current instrument that have notes.
func (e *Editor) siblings() []chart.TrackID {
	var out []chart.TrackID
	for d := chart.Easy; d <= chart.Expert; d++ {
		if id := (chart.TrackID{Instrument: e.Track.Instrument, Difficulty: d}); d != e.Track.Difficulty && e.Song.Has(id) {
			out = append(out, id)
		}
	}
	return out
}

// shareSpans gives a new track of a MIDI file the star power and solos the
// instrument has, as the file keeps one list for all difficulties.
func (e *Editor) shareSpans(t *chart.Track) {
	if e.Song.Format != chart.FormatMIDI || e.Song.Tracks[e.Track] != nil {
		return
	}
	if ids := e.siblings(); len(ids) > 0 {
		other := e.Song.Tracks[ids[0]]
		t.StarPower, t.Solos = slices.Clone(other.StarPower), slices.Clone(other.Solos)
	}
}

// shareCymbals carries the cymbals and toms of a MIDI drum track over to the
// other difficulties, as the file marks them for all at once.
func (e *Editor) shareCymbals(t *chart.Track) {
	if e.Song.Format != chart.FormatMIDI || e.Track.Instrument != chart.Drums {
		return
	}
	cymbal := map[Key]bool{}
	for _, n := range t.Notes {
		cymbal[keyOf(n)] = n.Cymbal
	}
	for _, id := range e.siblings() {
		old := e.Song.Tracks[id]
		other := cloneTrack(old)
		for i, n := range other.Notes {
			if c, ok := cymbal[keyOf(n)]; ok {
				other.Notes[i].Cymbal = c
			}
		}
		if !slices.Equal(old.Notes, other.Notes) {
			e.Song.Tracks[id] = other
			e.Song.Touch(id)
		}
	}
}

// Add places a note, taking the force and tap of the notes it joins.
func (e *Editor) Add(n chart.Note) {
	if n.Tick < 0 {
		return
	}
	notes := slices.Clone(e.Notes())
	switch {
	case e.Vocals():
		// One voice: a note replaces the one it starts on.
		notes = slices.DeleteFunc(notes, func(o chart.Note) bool {
			if o.Tick == n.Tick {
				n.Lyric = cmp.Or(n.Lyric, o.Lyric)
				return true
			}
			return false
		})
	case e.Track.Instrument.Fretted():
		// An open note has no fret held, so it stands alone.
		notes = slices.DeleteFunc(notes, func(o chart.Note) bool {
			return o.Tick == n.Tick && (o.Lane == chart.LaneOpen) != (n.Lane == chart.LaneOpen)
		})
		for _, o := range notes {
			if o.Tick == n.Tick {
				n.Force, n.Tap = o.Force, o.Tap
				break
			}
		}
	}
	e.setNotes(append(notes, n))
	e.Select([]Key{keyOf(n)}, false)
}

// Delete removes notes.
func (e *Editor) Delete(keys ...Key) {
	drop := map[Key]bool{}
	for _, k := range keys {
		drop[k] = true
		delete(e.selected, k)
	}
	e.setNotes(slices.DeleteFunc(slices.Clone(e.Notes()), func(n chart.Note) bool { return drop[keyOf(n)] }))
}

// DeleteSelection removes the selected notes.
func (e *Editor) DeleteSelection() {
	e.Delete(slices.Collect(maps.Keys(e.selected))...)
}

// Move shifts the selected notes in time and across lanes. lanes is the order
// the lanes are shown in; a note on a lane not in it, as an open note, keeps
// its lane.
func (e *Editor) Move(ticks int64, rows int, lanes []int) {
	if len(e.selected) == 0 || ticks == 0 && rows == 0 {
		return
	}
	selection := e.Selection()
	// The notes move together, so the edges stop all of them.
	for _, n := range selection {
		ticks = max(ticks, -n.Tick)
		if i := slices.Index(lanes, n.Lane); i >= 0 {
			rows = min(max(rows, -i), len(lanes)-1-i)
		}
	}
	notes := slices.DeleteFunc(slices.Clone(e.Notes()), e.Selected)
	for i, n := range selection {
		selection[i].Tick += ticks
		if at := slices.Index(lanes, n.Lane); at >= 0 {
			selection[i].Lane = lanes[at+rows]
		}
	}
	e.place(notes, selection)
}

// Stretch changes the length of the selected notes by a number of ticks.
func (e *Editor) Stretch(ticks int64) {
	notes := slices.Clone(e.Notes())
	for i, n := range notes {
		if !e.Selected(n) {
			continue
		}
		length := max(n.Length+ticks, 0)
		// A sustain ends before the next note of its lane.
		for _, o := range notes[i+1:] {
			if o.Lane == n.Lane && o.Tick > n.Tick || e.Vocals() && o.Tick > n.Tick {
				length = min(length, o.Tick-n.Tick)
				break
			}
		}
		notes[i].Length = length
	}
	e.setNotes(notes)
}

// change edits every selected note, and the notes of the same tick when all is
// set, as for what a whole chord shares.
func (e *Editor) change(all bool, f func(n *chart.Note)) {
	ticks := map[int64]bool{}
	for k := range e.selected {
		ticks[k.Tick] = true
	}
	notes := slices.Clone(e.Notes())
	for i, n := range notes {
		if e.Selected(n) || all && ticks[n.Tick] {
			f(&notes[i])
		}
	}
	e.setNotes(notes)
}

// SetForce forces the selected notes to be HOPOs or strums, or neither.
func (e *Editor) SetForce(f chart.Force) {
	e.change(true, func(n *chart.Note) { n.Force, n.Tap = f, false })
}

// toggle sets a flag on the selection, or clears it when all of it has it.
func (e *Editor) toggle(all bool, applies func(chart.Note) bool, field func(*chart.Note) *bool, also func(*chart.Note)) {
	on := false
	for _, n := range e.Selection() {
		if applies(n) && !*field(&n) {
			on = true
		}
	}
	e.change(all, func(n *chart.Note) {
		if applies(*n) {
			*field(n) = on
			if on && also != nil {
				also(n)
			}
		}
	})
}

func anyNote(chart.Note) bool { return true }

// ToggleTap makes the selection tap notes, or not.
func (e *Editor) ToggleTap() {
	e.toggle(true, anyNote, func(n *chart.Note) *bool { return &n.Tap }, func(n *chart.Note) { n.Force = chart.ForceAuto })
}

// ToggleCymbal swaps cymbals and toms.
func (e *Editor) ToggleCymbal() {
	e.toggle(false, func(n chart.Note) bool { return n.Lane >= 2 && n.Lane <= 4 }, func(n *chart.Note) *bool { return &n.Cymbal }, nil)
}

// ToggleAccent accents drum hits, or not.
func (e *Editor) ToggleAccent() {
	e.toggle(false, func(n chart.Note) bool { return n.Lane != chart.LaneKick }, func(n *chart.Note) *bool { return &n.Accent },
		func(n *chart.Note) { n.Ghost = false })
}

// ToggleGhost makes drum hits ghost notes, or not.
func (e *Editor) ToggleGhost() {
	e.toggle(false, func(n chart.Note) bool { return n.Lane != chart.LaneKick }, func(n *chart.Note) *bool { return &n.Ghost },
		func(n *chart.Note) { n.Accent = false })
}

// ToggleDoubleKick marks kicks as Expert+ only, or not.
func (e *Editor) ToggleDoubleKick() {
	if e.Track.Difficulty != chart.Expert {
		return
	}
	e.toggle(false, func(n chart.Note) bool { return n.Lane == chart.LaneKick }, func(n *chart.Note) *bool { return &n.DoubleKick }, nil)
}

// SetLyric changes the syllable of the selected vocal notes.
func (e *Editor) SetLyric(lyric string) {
	if e.Vocals() {
		// A MIDI text event in brackets is not a lyric.
		lyric = strings.TrimLeft(lyric, "[")
		e.change(false, func(n *chart.Note) { n.Lyric = lyric })
	}
}

// Copy remembers the selected notes.
func (e *Editor) Copy() int {
	if s := e.Selection(); len(s) > 0 {
		e.clip = s
	}
	return len(e.clip)
}

// Paste places the copied notes, the first at the given tick.
func (e *Editor) Paste(at int64) {
	if len(e.clip) == 0 || at < 0 {
		return
	}
	pasted := make([]chart.Note, 0, len(e.clip))
	for _, n := range e.clip {
		n.Tick += at - e.clip[0].Tick
		pasted = append(pasted, n)
	}
	e.place(slices.Clone(e.Notes()), pasted)
}

// fit makes a note one the current track can hold, or reports that it cannot.
// Notes come from elsewhere by pasting and moving.
func (e *Editor) fit(n chart.Note) (chart.Note, bool) {
	i := e.Track.Instrument
	out := chart.Note{Tick: n.Tick, Length: n.Length, Lane: n.Lane}
	switch {
	case i == chart.Vocals:
		out.Lyric = n.Lyric
		if e.Song.Format == chart.FormatChart {
			return chart.Note{Tick: n.Tick, Lyric: n.Lyric}, n.Lyric != ""
		}
		out.Length = max(n.Length, 1)
		return out, n.Lane >= 36 && n.Lane <= 84
	case i == chart.Drums:
		if n.Lane == chart.LaneOpen {
			out.Lane = chart.LaneKick
		}
		out.Cymbal = n.Cymbal && out.Lane >= 2 && out.Lane <= 4
		out.Accent, out.Ghost = n.Accent && out.Lane != chart.LaneKick, n.Ghost && out.Lane != chart.LaneKick
		out.DoubleKick = n.DoubleKick && out.Lane == chart.LaneKick && e.Track.Difficulty == chart.Expert
		return out, out.Lane <= 5
	}
	out.Force, out.Tap = n.Force, n.Tap
	last := 4
	if i.GHL() {
		last = 5
	}
	return out, n.Lane == chart.LaneOpen || n.Lane >= 0 && n.Lane <= last
}

// place puts notes among others and selects them. An open note has no fret held,
// so it does not share a tick with one.
func (e *Editor) place(notes, incoming []chart.Note) {
	open := map[int64]bool{}
	var fitted []chart.Note
	for _, n := range incoming {
		if n, ok := e.fit(n); ok {
			fitted = append(fitted, n)
			if e.Track.Instrument.Fretted() {
				open[n.Tick] = open[n.Tick] || n.Lane == chart.LaneOpen
			}
		}
	}
	// Among the incoming notes of a tick, an open one wins.
	fitted = slices.DeleteFunc(fitted, func(n chart.Note) bool { return open[n.Tick] && n.Lane != chart.LaneOpen })
	notes = slices.DeleteFunc(notes, func(o chart.Note) bool {
		isOpen, joined := open[o.Tick]
		return joined && isOpen != (o.Lane == chart.LaneOpen)
	})
	keys := make([]Key, 0, len(fitted))
	for _, n := range fitted {
		keys = append(keys, keyOf(n))
	}
	e.setNotes(append(notes, fitted...))
	e.Select(keys, false)
}
