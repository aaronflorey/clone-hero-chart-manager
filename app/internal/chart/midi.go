package chart

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"slices"
)

// midiEvent is one event with its absolute tick. data starts with the status
// byte; for a meta event it is 0xff, the type and the payload without its
// length, and for a system exclusive 0xf0 or 0xf7 and the payload.
type midiEvent struct {
	tick int64
	data []byte
}

type midiTrack struct {
	events []midiEvent
	end    int64
}

type midiSource struct {
	format uint16
	tracks []*midiTrack
}

func (t *midiTrack) name() string {
	for _, e := range t.events {
		if len(e.data) >= 2 && e.data[0] == 0xff && e.data[1] == 0x03 {
			return string(e.data[2:])
		}
	}
	return ""
}

func readVarLen(b []byte, i int) (int, int, bool) {
	v := 0
	for n := 0; n < 4 && i < len(b); n++ {
		c := b[i]
		i++
		v = v<<7 | int(c&0x7f)
		if c&0x80 == 0 {
			return v, i, true
		}
	}
	return 0, i, false
}

func appendVarLen(b []byte, v int64) []byte {
	v = min(max(v, 0), 0x0fffffff)
	var tmp [4]byte
	i := 3
	tmp[i] = byte(v & 0x7f)
	for v >>= 7; v > 0; v >>= 7 {
		i--
		tmp[i] = byte(v&0x7f) | 0x80
	}
	return append(b, tmp[i:]...)
}

// readMIDITrack stops at damage, keeping what came before, as the games do.
func readMIDITrack(b []byte) *midiTrack {
	t := &midiTrack{}
	tick, running := int64(0), byte(0)
	for i := 0; i < len(b); {
		delta, next, ok := readVarLen(b, i)
		if !ok || next >= len(b) {
			break
		}
		i = next
		tick = min(tick+int64(delta), maxTick)
		status := b[i]
		if status&0x80 != 0 {
			i++
		} else {
			// Rock Band charts rely on the running status after text events,
			// which the standard would cancel.
			status = running
		}
		switch {
		case status == 0xff:
			if i >= len(b) {
				return t
			}
			kind := b[i]
			size, start, ok := readVarLen(b, i+1)
			if !ok || start+size > len(b) {
				return t
			}
			i = start + size
			if kind == 0x2f {
				t.end = tick
				return t
			}
			t.events = append(t.events, midiEvent{tick, append([]byte{0xff, kind}, b[start:i]...)})
		case status == 0xf0 || status == 0xf7:
			size, start, ok := readVarLen(b, i)
			if !ok || start+size > len(b) {
				return t
			}
			i = start + size
			t.events = append(t.events, midiEvent{tick, append([]byte{status}, b[start:i]...)})
		case status >= 0x80 && status < 0xf0:
			running = status
			size := 2
			if status&0xf0 == 0xc0 || status&0xf0 == 0xd0 {
				size = 1
			}
			if i+size > len(b) {
				return t
			}
			t.events = append(t.events, midiEvent{tick, append([]byte{status}, b[i:i+size]...)})
			i += size
		default:
			return t
		}
		t.end = max(t.end, tick)
	}
	return t
}

func readMIDIFile(data []byte) (*midiSource, int64, error) {
	if len(data) < 14 || string(data[:4]) != "MThd" {
		return nil, 0, errors.New("not a MIDI file")
	}
	src := &midiSource{format: binary.BigEndian.Uint16(data[8:])}
	declared := int(binary.BigEndian.Uint16(data[10:]))
	division := binary.BigEndian.Uint16(data[12:])
	if division&0x8000 != 0 || division == 0 {
		return nil, 0, errors.New("MIDI files timed in frames are not supported")
	}
	// Tracks are found by their mark, not by their length, which some charts
	// get wrong, and no more of them than the header declares.
	mark := []byte("MTrk")
	find := func(from int) int {
		if from >= len(data) {
			return -1
		}
		if i := bytes.Index(data[from:], mark); i >= 0 {
			return from + i
		}
		return -1
	}
	for at := find(14); at >= 0 && (declared == 0 || len(src.tracks) < declared); {
		end := find(at + 8)
		if end < 0 {
			end = len(data)
		}
		src.tracks = append(src.tracks, readMIDITrack(data[min(at+8, end):end]))
		if end == len(data) {
			break
		}
		at = end
	}
	if len(src.tracks) == 0 {
		return nil, 0, errors.New("the MIDI file has no tracks")
	}
	return src, int64(division), nil
}

func (m *midiSource) encode(resolution int64) []byte {
	out := []byte("MThd\x00\x00\x00\x06")
	out = binary.BigEndian.AppendUint16(out, m.format)
	out = binary.BigEndian.AppendUint16(out, uint16(len(m.tracks)))
	out = binary.BigEndian.AppendUint16(out, uint16(resolution))
	for _, t := range m.tracks {
		var body []byte
		last := int64(0)
		for _, e := range t.events {
			body = appendVarLen(body, e.tick-last)
			last = max(last, e.tick)
			switch e.data[0] {
			case 0xff:
				body = append(body, 0xff, e.data[1])
				body = appendVarLen(body, int64(len(e.data)-2))
				body = append(body, e.data[2:]...)
			case 0xf0, 0xf7:
				body = append(body, e.data[0])
				body = appendVarLen(body, int64(len(e.data)-1))
				body = append(body, e.data[1:]...)
			default:
				body = append(body, e.data...)
			}
		}
		body = appendVarLen(body, t.end-last)
		body = append(body, 0xff, 0x2f, 0x00)
		out = append(out, "MTrk"...)
		out = binary.BigEndian.AppendUint32(out, uint32(len(body)))
		out = append(out, body...)
	}
	return out
}

// pending is an event to merge into a track. rank orders events of one tick:
// notes end, then markers start, then notes start.
type pending struct {
	midiEvent
	rank int
}

const (
	rankOff = iota
	rankText
	rankMarker
	rankNote
)

// merge replaces the events that drop takes with add, keeping the others in
// their order.
func (t *midiTrack) merge(drop func(e midiEvent) bool, add []pending) {
	var all []pending
	for _, e := range t.events {
		if drop(e) {
			continue
		}
		rank := rankNote
		switch {
		case len(e.data) >= 2 && e.data[0] == 0xff && e.data[1] == 0x03:
			rank = -1 // the track name stays first
		case isNoteOff(e.data):
			rank = rankOff
		case e.data[0] == 0xff:
			rank = rankText
		}
		all = append(all, pending{e, rank})
	}
	all = append(all, add...)
	slices.SortStableFunc(all, func(a, b pending) int {
		return cmp.Or(cmp.Compare(a.tick, b.tick), cmp.Compare(a.rank, b.rank))
	})
	t.events = t.events[:0:0]
	for _, p := range all {
		t.events = append(t.events, p.midiEvent)
		t.end = max(t.end, p.tick)
	}
}

func isNoteOn(data []byte) bool {
	return len(data) == 3 && data[0]&0xf0 == 0x90 && data[2] > 0
}

func isNoteOff(data []byte) bool {
	return len(data) == 3 && (data[0]&0xf0 == 0x80 || data[0]&0xf0 == 0x90 && data[2] == 0)
}

// midiNote is a note on with the matching note off.
type midiNote struct {
	tick, end int64
	key       int
	velocity  byte
}

func (t *midiTrack) notes() []midiNote {
	var out []midiNote
	open := [128]int{}
	for i := range open {
		open[i] = -1
	}
	for _, e := range t.events {
		on, off := isNoteOn(e.data), isNoteOff(e.data)
		if !on && !off {
			continue
		}
		key := int(e.data[1] & 0x7f)
		if i := open[key]; i >= 0 {
			out[i].end = e.tick
			open[key] = -1
		}
		if on {
			open[key] = len(out)
			out = append(out, midiNote{e.tick, -1, key, e.data[2]})
		}
	}
	for i := range out {
		if out[i].end < 0 {
			out[i].end = out[i].tick
		}
	}
	return out
}

// noteEvents are the on and off of a note.
func noteEvents(tick, length int64, key int, velocity byte, rank int) []pending {
	return []pending{
		{midiEvent{tick, []byte{0x90, byte(key), velocity}}, rank},
		{midiEvent{tick + max(length, 1), []byte{0x80, byte(key), 0}}, rankOff},
	}
}

func metaEvent(tick int64, kind byte, payload []byte, rank int) pending {
	return pending{midiEvent{tick, append([]byte{0xff, kind}, payload...)}, rank}
}

// The sysex types of the Phase Shift extension that the games read.
const (
	sysexOpen = 1
	sysexTap  = 4
	// sysexAll is the difficulty byte for every difficulty.
	sysexAll = 0xff
)

// phaseShift reads a marker sysex: "PS\0", 0, difficulty, type, on or off, 0xf7.
func phaseShift(data []byte) (difficulty, kind int, on, ok bool) {
	if len(data) < 8 || data[0] != 0xf0 || string(data[1:5]) != "PS\x00\x00" {
		return 0, 0, false, false
	}
	return int(data[5]), int(data[6]), data[7] == 1, true
}

func phaseShiftEvents(tick, length int64, difficulty, kind int) []pending {
	event := func(tick int64, on byte, rank int) pending {
		return pending{midiEvent{tick, []byte{0xf0, 'P', 'S', 0, 0, byte(difficulty), byte(kind), on, 0xf7}}, rank}
	}
	return []pending{event(tick, 1, rankMarker), event(tick+max(length, 1), 0, rankOff)}
}
