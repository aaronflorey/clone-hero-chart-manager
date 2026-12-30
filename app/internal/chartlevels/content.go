// Package chartlevels reads which difficulties and instruments a chart really
// has. song.ini does not say: diff_* is only an intensity, and often set for
// instruments nobody charted.
package chartlevels

import (
	"bytes"
	"encoding/binary"
	"regexp"
	"slices"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// Content is what a chart has. Levels is a subset of "emhx" (Easy to Expert),
// counted when any instrument has it. Insts is a subset of "gbdkv" (guitar,
// bass, drums, keys, vocals) with notes.
type Content struct {
	Levels string
	Insts  string
}

// set holds the level and instrument letters that were seen.
type set map[byte]bool

func (s set) ordered(order string) string {
	var b strings.Builder
	for i := range len(order) {
		if s[order[i]] {
			b.WriteByte(order[i])
		}
	}
	return b.String()
}

func content(levels, insts set) Content {
	return Content{Levels: levels.ordered("emhx"), Insts: insts.ordered("gbdkv")}
}

const space = "[" + songid.SpaceClass + "]"

var (
	sectionRe = regexp.MustCompile(`\[(Easy|Medium|Hard|Expert)([A-Za-z0-9]*)\]` + space + `*\{([^}]*)\}`)
	noteRe    = regexp.MustCompile(`=` + space + `*N` + space + `+[0-9]`)
	lyricRe   = regexp.MustCompile(`=` + space + `*E` + space + `+"?lyric` + space)

	chartLevel = map[string]byte{"Easy": 'e', "Medium": 'm', "Hard": 'h', "Expert": 'x'}
	// chartInst maps the rest of a section name to its instrument.
	chartInst = map[string]byte{
		"Single": 'g', "DoubleGuitar": 'g', "GHLGuitar": 'g', "GHLCoop": 'g',
		"DoubleBass": 'b', "GHLBass": 'b', "Drums": 'd', "Keyboard": 'k',
	}
)

// Chart reads a notes.chart: sections such as [ExpertDrums] with at least one
// note, and lyric events for vocals.
func Chart(text []byte) Content {
	levels, insts := set{}, set{}
	for _, m := range sectionRe.FindAllSubmatch(text, -1) {
		if !noteRe.Match(m[3]) {
			continue
		}
		levels[chartLevel[string(m[1])]] = true
		if inst, ok := chartInst[string(m[2])]; ok {
			insts[inst] = true
		}
	}
	if lyricRe.Match(text) {
		insts['v'] = true
	}
	return content(levels, insts)
}

// MIDI note ranges per difficulty (Rock Band / Clone Hero). Notes 40-59 are
// hand animation on 5-fret and drums, so Easy starts at 60. Expert starts at 95
// for the double kick (Expert+). 6-fret (GHL) has its open note two lower.
type levelRange struct {
	level    byte
	from, to int
}

var (
	ranges    = []levelRange{{'e', 60, 66}, {'m', 72, 78}, {'h', 84, 90}, {'x', 95, 102}}
	rangesGHL = []levelRange{{'e', 58, 66}, {'m', 70, 78}, {'h', 82, 90}, {'x', 94, 102}}
)

// readVar reads a variable length quantity at i and returns where it ends.
func readVar(b []byte, i int) (int, int) {
	v := 0
	for n := 0; n < 4 && i < len(b); n++ {
		c := b[i]
		i++
		v = v<<7 | int(c&0x7f)
		if c&0x80 == 0 {
			break
		}
	}
	return v, i
}

type track struct {
	name  string
	notes [128]bool
}

func (t *track) any(from, to int) bool {
	for n := from; n <= to; n++ {
		if t.notes[n] {
			return true
		}
	}
	return false
}

// readTrack reads the events in b[i:end]. It tolerates damage the way the games
// do, so it is not a strict MIDI parser.
func readTrack(b []byte, i, end int) track {
	var t track
	// at is a byte that may lie past the end of a damaged file.
	at := func(i int) int {
		if i < len(b) {
			return int(b[i])
		}
		return -1
	}
	// The running status is the last channel status. By the standard meta and
	// sysex events cancel it, but Rock Band and Magma files rely on it after
	// text events.
	running := 0
	for i < end {
		_, i = readVar(b, i) // delta time
		if i >= end {
			break
		}
		status := running
		if b[i]&0x80 != 0 {
			status = int(b[i])
			i++
		} else if running == 0 {
			break // damaged track
		}
		switch status {
		case 0xff:
			kind := at(i)
			size, j := readVar(b, i+1)
			if kind == 0x03 && t.name == "" && j < end {
				t.name = latin1(b[j:min(j+size, end)])
			}
			if kind == 0x2f {
				return t
			}
			i = j + size
		case 0xf0, 0xf7:
			size, j := readVar(b, i)
			i = j + size
		default:
			running = status
			switch status & 0xf0 {
			case 0x90:
				if at(i+1) > 0 {
					t.notes[b[i]&0x7f] = true
				}
				i += 2
			case 0xc0, 0xd0:
				i++
			default:
				i += 2
			}
		}
	}
	return t
}

func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// midiInst is the instrument of a track by its uppercase name, or 0.
func midiInst(name string) byte {
	switch {
	case strings.Contains(name, "ANIM"):
		return 0
	case strings.HasPrefix(name, "PART GUITAR"):
		return 'g'
	case strings.HasPrefix(name, "PART BASS"):
		return 'b'
	case name == "PART DRUMS" || strings.HasPrefix(name, "PART DRUMS_2X") || strings.HasPrefix(name, "PART REAL_DRUMS"):
		return 'd'
	case name == "PART KEYS" || strings.HasPrefix(name, "PART REAL_KEYS"):
		return 'k'
	case name == "PART VOCALS" || name == "HARM1" || name == "PART HARM1":
		return 'v'
	}
	return 0
}

var unplayedRe = regexp.MustCompile(`VOCAL|HARM|REAL_|ANIM`)

func (t *track) addTo(levels, insts set) {
	name := strings.ToUpper(t.name)
	inst := midiInst(name)
	switch {
	// Vocals and pro keys have no difficulty ranges; having notes is enough.
	case inst == 'v':
		if t.any(36, 84) {
			insts['v'] = true
		}
	case strings.HasPrefix(name, "PART REAL_KEYS"):
		if t.any(48, 72) {
			insts['k'] = true
		}
	case strings.HasPrefix(name, "PART ") && !unplayedRe.MatchString(name):
		table := ranges
		if strings.Contains(name, "GHL") {
			table = rangesGHL
		}
		for _, r := range table {
			if !t.any(r.from, r.to) {
				continue
			}
			levels[r.level] = true
			if inst != 0 {
				insts[inst] = true
			}
		}
	}
}

// MIDI reads a notes.mid.
func MIDI(b []byte) Content {
	levels, insts := set{}, set{}
	if len(b) < 14 || string(b[:4]) != "MThd" {
		return content(levels, insts)
	}
	// Tracks are found by their "MTrk" mark, not by their length, which some
	// charts get wrong. But no more of them than the header declares: damaged
	// files have leftover tracks behind, which the games do not read.
	declared := int(binary.BigEndian.Uint16(b[10:]))
	p := 8 + int(binary.BigEndian.Uint32(b[4:]))
	mark := []byte("MTrk")
	find := func(from int) int {
		if from >= len(b) {
			return -1
		}
		if i := bytes.Index(b[from:], mark); i >= 0 {
			return from + i
		}
		return -1
	}
	for tracks := 0; declared == 0 || tracks < declared; tracks++ {
		at := find(p)
		if at < 0 {
			break
		}
		end := find(at + 8)
		if end < 0 {
			end = len(b)
		}
		p = end
		t := readTrack(b, at+8, end)
		t.addTo(levels, insts)
	}
	return content(levels, insts)
}

// MaskDifficulties keeps the song.ini tiers of instruments that have notes.
// With no instruments detected (empty or unreadable notes) d is kept, rather
// than hiding a whole chart by mistake. An instrument with notes that song.ini
// does not rate at all (unrated) shows as charted with tier 0.
func MaskDifficulties(d model.InstrumentDifficulties, insts string, unrated []string) model.InstrumentDifficulties {
	if insts == "" {
		return d
	}
	for _, f := range []struct {
		name   string
		letter string
		tier   **int
	}{
		{"guitar", "g", &d.Guitar},
		{"bass", "b", &d.Bass},
		{"drums", "d", &d.Drums},
		{"keys", "k", &d.Keys},
		{"vocals", "v", &d.Vocals},
	} {
		switch {
		case !strings.Contains(insts, f.letter):
			*f.tier = nil
		case *f.tier == nil && slices.Contains(unrated, f.name):
			*f.tier = new(int)
		}
	}
	return d
}
