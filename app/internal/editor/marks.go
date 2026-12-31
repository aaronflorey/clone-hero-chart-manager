package editor

import (
	"cmp"
	"slices"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chart"
)

// toggleSpan removes the spans that overlap a range, or adds one over it.
func toggleSpan(spans []chart.Span, add chart.Span) []chart.Span {
	out := slices.DeleteFunc(slices.Clone(spans), func(s chart.Span) bool {
		return s.Tick < add.End() && add.Tick < max(s.End(), s.Tick+1)
	})
	if len(out) == len(spans) {
		out = append(out, add)
		slices.SortFunc(out, func(a, b chart.Span) int { return cmp.Compare(a.Tick, b.Tick) })
	}
	return out
}

// selectionSpan is the stretch the selected notes cover.
func (e *Editor) selectionSpan() (chart.Span, bool) {
	s := e.Selection()
	if len(s) == 0 {
		return chart.Span{}, false
	}
	start, end := s[0].Tick, int64(0)
	for _, n := range s {
		end = max(end, n.Tick+max(n.Length, 1))
	}
	return chart.Span{Tick: start, Length: end - start}, true
}

// setSpans changes the spans of the current instrument. A MIDI file keeps one
// list for all difficulties, so there all of them change.
func (e *Editor) setSpans(change func(t *chart.Track)) {
	before := e.snapshot()
	t := cloneTrack(e.Song.Tracks[e.Track])
	change(t)
	e.Song.Tracks[e.Track] = t
	e.Song.Touch(e.Track)
	if e.Song.Format == chart.FormatMIDI {
		for _, id := range e.siblings() {
			other := cloneTrack(e.Song.Tracks[id])
			other.StarPower, other.Solos = slices.Clone(t.StarPower), slices.Clone(t.Solos)
			e.Song.Tracks[id] = other
			e.Song.Touch(id)
		}
	}
	e.commit(before)
}

// TogglePhrase adds a star power phrase over the selection, or removes those it
// touches. On vocals the phrase is a sung line.
func (e *Editor) TogglePhrase() {
	span, ok := e.selectionSpan()
	if !ok {
		return
	}
	if e.Vocals() {
		before := e.snapshot()
		e.Song.Vocals.Phrases = toggleSpan(e.Song.Vocals.Phrases, span)
		e.Song.Dirty.Vocals = true
		e.commit(before)
		return
	}
	e.setSpans(func(t *chart.Track) { t.StarPower = toggleSpan(t.StarPower, span) })
}

// ToggleSolo adds a solo over the selection, or removes those it touches.
func (e *Editor) ToggleSolo() {
	span, ok := e.selectionSpan()
	if !ok || e.Vocals() {
		return
	}
	e.setSpans(func(t *chart.Track) { t.Solos = toggleSpan(t.Solos, span) })
}

// put replaces the item of a tick in a sorted list, or removes it when item is
// nil.
func put[T any](list []T, tick int64, at func(T) int64, item *T) []T {
	out := slices.DeleteFunc(slices.Clone(list), func(v T) bool { return at(v) == tick })
	if item != nil {
		out = append(out, *item)
		slices.SortStableFunc(out, func(a, b T) int { return cmp.Compare(at(a), at(b)) })
	}
	return out
}

func tempoTick(t chart.Tempo) int64     { return t.Tick }
func timeSigTick(t chart.TimeSig) int64 { return t.Tick }
func sectionTick(s chart.Section) int64 { return s.Tick }

// MinBPM and MaxBPM bound the tempo.
const (
	MinBPM = 1
	MaxBPM = 1000
)

// TempoAt is the tempo and time signature in force at a tick.
func (e *Editor) TempoAt(tick int64) (bpm float64, sig chart.TimeSig) {
	bpm, sig = 120, chart.TimeSig{Num: 4, Den: 4}
	for _, t := range e.Song.Tempos {
		if t.Tick <= tick {
			bpm = float64(t.MilliBPM) / 1000
		}
	}
	for _, t := range e.Song.TimeSigs {
		if t.Tick <= tick {
			sig = t
		}
	}
	return bpm, sig
}

// SectionAt is the name of the section that starts at a tick.
func (e *Editor) SectionAt(tick int64) string {
	for _, s := range e.Song.Sections {
		if s.Tick == tick {
			return s.Name
		}
	}
	return ""
}

func (e *Editor) setSync(tempos []chart.Tempo, sigs []chart.TimeSig) {
	if slices.Equal(tempos, e.Song.Tempos) && slices.Equal(sigs, e.Song.TimeSigs) {
		return
	}
	before := e.snapshot()
	e.Song.Tempos, e.Song.TimeSigs = tempos, sigs
	e.Song.Dirty.Sync = true
	e.commit(before)
}

// SetTempo places a tempo change.
func (e *Editor) SetTempo(tick int64, bpm float64) {
	if !(bpm >= MinBPM && bpm <= MaxBPM) || tick < 0 {
		return
	}
	t := chart.Tempo{Tick: tick, MilliBPM: int64(bpm*1000 + 0.5)}
	e.setSync(put(e.Song.Tempos, tick, tempoTick, &t), e.Song.TimeSigs)
}

// SetTimeSig places a time signature change.
func (e *Editor) SetTimeSig(tick int64, num, den int) {
	if num < 1 || num > 99 || tick < 0 || den < 1 || den > 64 || den&(den-1) != 0 {
		return
	}
	t := chart.TimeSig{Tick: tick, Num: num, Den: den}
	e.setSync(e.Song.Tempos, put(e.Song.TimeSigs, tick, timeSigTick, &t))
}

// RemoveSync removes the tempo and signature changes of a tick. The ones at the
// start of the song stay.
func (e *Editor) RemoveSync(tick int64) {
	if tick > 0 {
		e.setSync(put(e.Song.Tempos, tick, tempoTick, nil), put(e.Song.TimeSigs, tick, timeSigTick, nil))
	}
}

// SetSection names the section starting at a tick; an empty name removes it.
func (e *Editor) SetSection(tick int64, name string) {
	if tick < 0 || e.SectionAt(tick) == name {
		return
	}
	var section *chart.Section
	if name != "" {
		section = &chart.Section{Tick: tick, Name: name}
	}
	before := e.snapshot()
	e.Song.Sections = put(e.Song.Sections, tick, sectionTick, section)
	e.Song.Dirty.Sections = true
	e.commit(before)
}
