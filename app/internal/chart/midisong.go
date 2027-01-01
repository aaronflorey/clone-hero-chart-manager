package chart

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// The MIDI track names of the instruments.
var midiNames = map[Instrument]string{
	Guitar: "PART GUITAR", Bass: "PART BASS", Rhythm: "PART RHYTHM", CoopGuitar: "PART GUITAR COOP",
	Keys: "PART KEYS", Drums: "PART DRUMS", GHLGuitar: "PART GUITAR GHL", GHLBass: "PART BASS GHL",
	Vocals: "PART VOCALS",
}

func midiInstrument(name string) (Instrument, bool) {
	if name == "T1 GEMS" {
		return Guitar, true
	}
	for instrument, n := range midiNames {
		if strings.EqualFold(n, name) {
			return instrument, true
		}
	}
	return 0, false
}

// The notes of a MIDI track that are not gems of one difficulty.
const (
	noteTapAll    = 104
	noteSolo      = 103
	noteStarPower = 116
	notePhrase    = 105
	vocalLow      = 36
	vocalHigh     = 84
	note2xKick    = 95
	noteTomYellow = 110
	accent        = 127
	ghost         = 1
)

// layout is where the notes of a difficulty sit.
type layout struct {
	// base is the key of lane 0, and lanes the number of frets or pads.
	base, lanes int
	// hopo and strum are the force markers, 0 for none.
	hopo, strum int
}

func midiLayout(instrument Instrument, d Difficulty) layout {
	switch {
	case instrument == Drums:
		return layout{base: 60 + 12*int(d), lanes: 6}
	case instrument.GHL():
		// The open note is at the base, below the first white fret.
		base := 58 + 12*int(d)
		return layout{base: base, lanes: 7, hopo: base + 7, strum: base + 8}
	}
	base := 60 + 12*int(d)
	return layout{base: base, lanes: 5, hopo: base + 5, strum: base + 6}
}

func (l layout) lane(instrument Instrument, key int, enhancedOpens bool) (int, bool) {
	i := key - l.base
	switch {
	case instrument.GHL():
		if i == 0 {
			return LaneOpen, true
		}
		return i - 1, i > 0 && i < l.lanes
	case i == -1 && enhancedOpens && instrument.Fretted():
		return LaneOpen, true
	}
	return i, i >= 0 && i < l.lanes
}

type spanList []Span

// covers reports whether a tick lies in one of the spans.
func (s spanList) covers(tick int64) bool {
	for _, span := range s {
		if tick >= span.Tick && tick < span.Tick+max(span.Length, 1) {
			return true
		}
	}
	return false
}

func spansOf(notes []midiNote, key int) spanList {
	var out spanList
	for _, n := range notes {
		if n.key == key {
			out = append(out, Span{n.tick, n.end - n.tick})
		}
	}
	return out
}

func (t *midiTrack) hasText(text string) bool {
	for _, e := range t.events {
		if len(e.data) > 2 && e.data[0] == 0xff && e.data[1] <= 0x07 && e.data[1] != 0x03 {
			if strings.Trim(string(e.data[2:]), "[]") == text {
				return true
			}
		}
	}
	return false
}

// sysexSpans pairs the sysex markers of a kind by difficulty.
func (t *midiTrack) sysexSpans(kind int) map[int]spanList {
	out, open := map[int]spanList{}, map[int]int64{}
	for _, e := range t.events {
		d, k, on, ok := phaseShift(e.data)
		if !ok || k != kind {
			continue
		}
		if on {
			open[d] = e.tick
		} else if start, ok := open[d]; ok {
			out[d] = append(out[d], Span{start, e.tick - start})
			delete(open, d)
		}
	}
	return out
}

// spNote is the key marking star power in a track: old charts use the solo key.
func spNote(notes []midiNote, opts Options) int {
	if opts.MultiplierNote == noteSolo && len(spansOf(notes, noteStarPower)) == 0 {
		return noteSolo
	}
	return noteStarPower
}

// sustain is the length of a gem. Writing a note without sustain takes a tick.
func sustain(n midiNote) int64 {
	if n.end-n.tick <= 1 {
		return 0
	}
	return n.end - n.tick
}

// ParseMIDI reads a notes.mid.
func ParseMIDI(data []byte, opts Options) (*Song, error) {
	src, resolution, err := readMIDIFile(data)
	if err != nil {
		return nil, err
	}
	s := &Song{Format: FormatMIDI, Resolution: resolution, Tracks: map[TrackID]*Track{}, midi: src}
	s.HOPOThreshold = hopoThreshold(FormatMIDI, resolution, opts)
	s.options = opts
	s.parseMIDISync()
	for i, track := range src.tracks {
		name := track.name()
		if strings.EqualFold(name, "EVENTS") {
			s.parseMIDISections(track)
			continue
		}
		instrument, ok := midiInstrument(name)
		if !ok || i == 0 && len(src.tracks) > 1 {
			continue
		}
		if instrument == Vocals {
			s.parseMIDIVocals(track)
		} else {
			s.parseMIDIInstrument(track, instrument, opts)
		}
	}
	return s, nil
}

func (s *Song) parseMIDISync() {
	for _, e := range s.midi.tracks[0].events {
		if len(e.data) < 2 || e.data[0] != 0xff {
			continue
		}
		p := e.data[2:]
		switch {
		case e.data[1] == 0x51 && len(p) == 3:
			us := int64(p[0])<<16 | int64(p[1])<<8 | int64(p[2])
			if us > 0 {
				s.Tempos = append(s.Tempos, Tempo{e.tick, (60_000_000_000 + us/2) / us})
			}
		case e.data[1] == 0x58 && len(p) >= 2 && p[0] > 0:
			s.TimeSigs = append(s.TimeSigs, TimeSig{e.tick, int(p[0]), 1 << min(p[1], 6)})
		}
	}
}

// bracketed removes the brackets MIDI events are written in.
func bracketed(text string) string {
	if strings.HasPrefix(text, "[") {
		if end := strings.LastIndex(text, "]"); end > 0 {
			return text[1:end]
		}
	}
	return text
}

func isText(data []byte) bool {
	return len(data) >= 2 && data[0] == 0xff && (data[1] == 0x01 || data[1] == 0x05 || data[1] == 0x06)
}

func decodeText(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	out, err := charmap.ISO8859_1.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(out)
}

func (s *Song) parseMIDISections(track *midiTrack) {
	for _, e := range track.events {
		if !isText(e.data) {
			continue
		}
		if name, ok := sectionName(bracketed(decodeText(e.data[2:]))); ok {
			s.Sections = append(s.Sections, Section{e.tick, name})
		}
	}
}

func (s *Song) parseMIDIInstrument(track *midiTrack, instrument Instrument, opts Options) {
	notes := track.notes()
	enhanced := track.hasText("ENHANCED_OPENS")
	dynamics := track.hasText("ENABLE_CHART_DYNAMICS")
	sp := spNote(notes, opts)
	starPower := spansOf(notes, sp)
	var solos spanList
	if sp != noteSolo {
		solos = spansOf(notes, noteSolo)
	}
	var toms [3]spanList
	if instrument == Drums {
		for i := range toms {
			toms[i] = spansOf(notes, noteTomYellow+i)
		}
	}
	opens, taps := track.sysexSpans(sysexOpen), track.sysexSpans(sysexTap)
	allTaps := append(spansOf(notes, noteTapAll), taps[sysexAll]...)

	for d := Easy; d <= Expert; d++ {
		l := midiLayout(instrument, d)
		force := map[Force]spanList{}
		if l.hopo > 0 {
			force[ForceHOPO], force[ForceStrum] = spansOf(notes, l.hopo), spansOf(notes, l.strum)
		}
		t := &Track{}
		for _, n := range notes {
			lane, ok := l.lane(instrument, n.key, enhanced)
			note := Note{Tick: n.tick, Length: sustain(n), Lane: lane}
			if instrument == Drums && d == Expert && n.key == note2xKick {
				ok, note.Lane, note.DoubleKick = true, LaneKick, true
			}
			if !ok {
				continue
			}
			switch {
			case instrument == Drums:
				note.Cymbal = lane >= 2 && lane <= 4 && !toms[lane-2].covers(n.tick)
				if dynamics && note.Lane != LaneKick {
					note.Accent, note.Ghost = n.velocity == accent, n.velocity == ghost
				}
			default:
				if opens[int(d)].covers(n.tick) || opens[sysexAll].covers(n.tick) {
					note.Lane = LaneOpen
				}
				note.Tap = allTaps.covers(n.tick) || taps[int(d)].covers(n.tick)
				switch {
				case force[ForceHOPO].covers(n.tick):
					note.Force = ForceHOPO
				case force[ForceStrum].covers(n.tick):
					note.Force = ForceStrum
				}
			}
			t.Notes = append(t.Notes, note)
		}
		if len(t.Notes) == 0 {
			continue
		}
		SortNotes(t.Notes)
		t.Notes = slices.CompactFunc(t.Notes, func(a, b Note) bool {
			return a.Tick == b.Tick && a.Lane == b.Lane && a.DoubleKick == b.DoubleKick
		})
		t.StarPower, t.Solos = slices.Clone(starPower), slices.Clone(solos)
		s.Tracks[TrackID{instrument, d}] = t
	}
}

func (s *Song) parseMIDIVocals(track *midiTrack) {
	notes := track.notes()
	lyrics := map[int64]string{}
	for _, e := range track.events {
		if isText(e.data) {
			if text := decodeText(e.data[2:]); !strings.HasPrefix(text, "[") {
				lyrics[e.tick] = text
			}
		}
	}
	for _, n := range notes {
		switch {
		case n.key >= vocalLow && n.key <= vocalHigh:
			s.Vocals.Notes = append(s.Vocals.Notes, Note{Tick: n.tick, Length: n.end - n.tick, Lane: n.key, Lyric: lyrics[n.tick]})
		case n.key == notePhrase:
			s.Vocals.Phrases = append(s.Vocals.Phrases, Span{n.tick, n.end - n.tick})
		}
	}
	slices.SortStableFunc(s.Vocals.Notes, func(a, b Note) int { return cmp.Compare(a.Tick, b.Tick) })
	sortSpans(s.Vocals.Phrases)
}

// midiTrackNamed returns the track with a name, adding it if there is none.
func (m *midiSource) midiTrackNamed(match func(string) bool, name string) *midiTrack {
	for i, t := range m.tracks {
		if (i > 0 || len(m.tracks) == 1) && match(t.name()) {
			return t
		}
	}
	t := &midiTrack{events: []midiEvent{{0, append([]byte{0xff, 0x03}, name...)}}}
	m.tracks = append(m.tracks, t)
	m.format = 1
	return t
}

func (s *Song) midiBytes() ([]byte, error) {
	if s.Dirty.Sync {
		s.writeMIDISync()
	}
	if s.Dirty.Sections {
		s.writeMIDISections()
	}
	if s.Dirty.Vocals {
		s.writeMIDIVocals()
	}
	for _, instrument := range Instruments {
		if instrument == Vocals {
			continue
		}
		var touched []Difficulty
		for d := Easy; d <= Expert; d++ {
			if s.Dirty.Tracks[TrackID{instrument, d}] {
				touched = append(touched, d)
			}
		}
		if len(touched) > 0 {
			s.writeMIDIInstrument(instrument)
		}
	}
	return s.midi.encode(s.Resolution), nil
}

func (s *Song) writeMIDISync() {
	var add []pending
	for _, t := range s.TimeSigs {
		add = append(add, metaEvent(t.Tick, 0x58, []byte{byte(t.Num), byte(log2(t.Den)), 24, 8}, rankText))
	}
	for _, t := range s.Tempos {
		us := min((60_000_000_000+t.MilliBPM/2)/max(t.MilliBPM, 1), 0xffffff)
		add = append(add, metaEvent(t.Tick, 0x51, []byte{byte(us >> 16), byte(us >> 8), byte(us)}, rankText))
	}
	s.midi.tracks[0].merge(func(e midiEvent) bool {
		return len(e.data) >= 2 && e.data[0] == 0xff && (e.data[1] == 0x51 || e.data[1] == 0x58)
	}, add)
}

func (s *Song) writeMIDISections() {
	track := s.midi.midiTrackNamed(func(n string) bool { return strings.EqualFold(n, "EVENTS") }, "EVENTS")
	var add []pending
	for _, sec := range s.Sections {
		add = append(add, metaEvent(sec.Tick, 0x01, []byte("[section "+quoted(sec.Name)+"]"), rankText))
	}
	track.merge(func(e midiEvent) bool {
		if !isText(e.data) {
			return false
		}
		_, ok := sectionName(bracketed(decodeText(e.data[2:])))
		return ok
	}, add)
}

func (s *Song) writeMIDIVocals() {
	if len(s.Vocals.Notes) == 0 && len(s.Vocals.Phrases) == 0 && !s.hasMIDITrack(Vocals) {
		return
	}
	track := s.midi.midiTrackNamed(func(n string) bool { return strings.EqualFold(n, midiNames[Vocals]) }, midiNames[Vocals])
	// Lyrics stay the kind of text event the file used.
	kind := byte(0x05)
	for _, e := range track.events {
		if isText(e.data) && !strings.HasPrefix(string(e.data[2:]), "[") {
			kind = e.data[1]
			break
		}
	}
	var add []pending
	for _, n := range s.Vocals.Notes {
		if n.Lyric != "" {
			add = append(add, metaEvent(n.Tick, kind, []byte(n.Lyric), rankText))
		}
		add = append(add, noteEvents(n.Tick, n.Length, n.Lane, 100, rankNote)...)
	}
	for _, p := range s.Vocals.Phrases {
		add = append(add, noteEvents(p.Tick, p.Length, notePhrase, 100, rankMarker)...)
	}
	track.merge(func(e midiEvent) bool {
		if isText(e.data) {
			return !strings.HasPrefix(string(e.data[2:]), "[")
		}
		if !isNoteOn(e.data) && !isNoteOff(e.data) {
			return false
		}
		key := int(e.data[1])
		return key >= vocalLow && key <= vocalHigh || key == notePhrase
	}, add)
}

func (s *Song) hasMIDITrack(instrument Instrument) bool {
	return slices.ContainsFunc(s.midi.tracks, func(t *midiTrack) bool {
		got, ok := midiInstrument(t.name())
		return ok && got == instrument
	})
}

// writeMIDIInstrument regenerates the gems and markers of all difficulties of
// an instrument, which share a track.
func (s *Song) writeMIDIInstrument(instrument Instrument) {
	ids := [4]TrackID{{instrument, Easy}, {instrument, Medium}, {instrument, Hard}, {instrument, Expert}}
	if !s.hasMIDITrack(instrument) && !slices.ContainsFunc(ids[:], s.Has) {
		return
	}
	track := s.midi.midiTrackNamed(func(n string) bool {
		got, ok := midiInstrument(n)
		return ok && got == instrument
	}, midiNames[instrument])
	notes := track.notes()
	enhanced := track.hasText("ENHANCED_OPENS")
	dynamics := track.hasText("ENABLE_CHART_DYNAMICS")
	sp := spNote(notes, s.options)

	var add []pending
	var starPower, solos []Span
	toms := [3]map[int64]bool{{}, {}, {}}
	accented := false
	for d := Easy; d <= Expert; d++ {
		t := s.Tracks[TrackID{instrument, d}]
		if t == nil {
			continue
		}
		starPower, solos = append(starPower, t.StarPower...), append(solos, t.Solos...)
		l := midiLayout(instrument, d)
		SortNotes(t.Notes)
		for i, n := range t.Notes {
			key, velocity := l.base+n.Lane, byte(100)
			switch {
			case instrument.GHL() && n.Lane == LaneOpen:
				key = l.base
			case instrument.GHL():
				key = l.base + 1 + n.Lane
			case n.Lane == LaneOpen && enhanced:
				key = l.base - 1
			case n.Lane == LaneOpen:
				key = l.base // turned open by a sysex marker
			case instrument == Drums && n.DoubleKick && d == Expert:
				key = note2xKick
			}
			if instrument == Drums {
				switch {
				case n.Accent:
					velocity, accented = accent, true
				case n.Ghost:
					velocity, accented = ghost, true
				}
				if n.Lane >= 2 && n.Lane <= 4 && !n.Cymbal {
					toms[n.Lane-2][n.Tick] = true
				}
			}
			add = append(add, noteEvents(n.Tick, n.Length, key, velocity, rankNote)...)
			if !instrument.Fretted() || i > 0 && t.Notes[i-1].Tick == n.Tick {
				continue
			}
			if n.Lane == LaneOpen && !enhanced && !instrument.GHL() {
				add = append(add, phaseShiftEvents(n.Tick, 1, int(d), sysexOpen)...)
			}
			if n.Tap {
				add = append(add, phaseShiftEvents(n.Tick, 1, int(d), sysexTap)...)
			}
			switch n.Force {
			case ForceHOPO:
				add = append(add, noteEvents(n.Tick, 1, l.hopo, 100, rankMarker)...)
			case ForceStrum:
				add = append(add, noteEvents(n.Tick, 1, l.strum, 100, rankMarker)...)
			}
		}
	}
	for _, span := range unionSpans(starPower) {
		add = append(add, noteEvents(span.Tick, span.Length, sp, 100, rankMarker)...)
	}
	if sp != noteSolo {
		for _, span := range unionSpans(solos) {
			add = append(add, noteEvents(span.Tick, span.Length, noteSolo, 100, rankMarker)...)
		}
	}
	for i, ticks := range toms {
		for tick := range ticks {
			add = append(add, noteEvents(tick, 1, noteTomYellow+i, 100, rankMarker)...)
		}
	}
	if accented && !dynamics {
		add = append(add, metaEvent(0, 0x01, []byte("[ENABLE_CHART_DYNAMICS]"), rankText))
	}

	owned := map[int]bool{noteSolo: true, noteStarPower: true}
	for d := Easy; d <= Expert; d++ {
		l := midiLayout(instrument, d)
		for i := range l.lanes {
			owned[l.base+i] = true
		}
		if l.hopo > 0 {
			owned[l.hopo], owned[l.strum] = true, true
		}
		if enhanced && instrument.Fretted() && !instrument.GHL() {
			owned[l.base-1] = true
		}
	}
	if instrument == Drums {
		owned[note2xKick] = true
		for i := range 3 {
			owned[noteTomYellow+i] = true
		}
	} else {
		owned[noteTapAll] = true
	}
	track.merge(func(e midiEvent) bool {
		if isNoteOn(e.data) || isNoteOff(e.data) {
			return owned[int(e.data[1])]
		}
		_, kind, _, ok := phaseShift(e.data)
		return ok && instrument != Drums && (kind == sysexOpen || kind == sysexTap)
	}, add)
}

// unionSpans joins the spans of the difficulties of a MIDI track.
func unionSpans(spans []Span) []Span {
	spans = slices.Clone(spans)
	sortSpans(spans)
	var out []Span
	for _, s := range spans {
		if n := len(out); n > 0 && s.Tick < out[n-1].End() {
			out[n-1].Length = max(out[n-1].End(), s.End()) - out[n-1].Tick
			continue
		}
		out = append(out, s)
	}
	return out
}
