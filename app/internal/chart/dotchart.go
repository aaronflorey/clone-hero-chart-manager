package chart

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/unicode"
)

// chartSection is one [Name] { } block, with its lines as they were.
type chartSection struct {
	name  string
	lines []string
}

type chartSource struct {
	sections []*chartSection
	bom      bool
	newline  string
}

func (c *chartSource) section(name string) *chartSection {
	for _, s := range c.sections {
		if s.name == name {
			return s
		}
	}
	return nil
}

func (c *chartSource) ensure(name string) *chartSection {
	s := c.section(name)
	if s == nil {
		s = &chartSection{name: name}
		c.sections = append(c.sections, s)
	}
	return s
}

func newChartSource(name string, resolution int) *chartSource {
	return &chartSource{newline: "\r\n", sections: []*chartSection{
		{name: "Song", lines: []string{
			fmt.Sprintf("  Name = %q", name),
			"  Offset = 0",
			fmt.Sprintf("  Resolution = %d", resolution),
		}},
		{name: "SyncTrack"},
		{name: "Events"},
	}}
}

var chartInstruments = map[Instrument]string{
	Guitar: "Single", Bass: "DoubleBass", Rhythm: "DoubleRhythm", CoopGuitar: "DoubleGuitar",
	Keys: "Keyboard", Drums: "Drums", GHLGuitar: "GHLGuitar", GHLBass: "GHLBass",
}

func chartSectionName(id TrackID) string {
	return id.Difficulty.String() + chartInstruments[id.Instrument]
}

// event is a line "tick = type rest".
type event struct {
	tick int64
	kind string
	rest string
}

func parseEvent(line string) (event, bool) {
	left, right, ok := strings.Cut(line, "=")
	if !ok {
		return event{}, false
	}
	tick, err := strconv.ParseInt(strings.TrimSpace(left), 10, 64)
	if err != nil || tick < 0 || tick > maxTick {
		return event{}, false
	}
	kind, rest, _ := strings.Cut(strings.TrimSpace(right), " ")
	return event{tick, kind, strings.TrimSpace(rest)}, true
}

// maxTick bounds positions, far past any song, so that damaged files cannot
// overflow the arithmetic on them.
const maxTick = 1 << 30

func numbers(s string) []int64 {
	var out []int64
	for f := range strings.FieldsSeq(s) {
		n, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			break
		}
		out = append(out, min(max(n, 0), maxTick))
	}
	return out
}

// eventText is the quoted text of an E line of [Events].
func eventText(rest string) string {
	return strings.TrimSuffix(strings.TrimPrefix(rest, `"`), `"`)
}

func splitSections(text string) []*chartSection {
	var out []*chartSection
	var cur *chartSection
	open := false
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && !open:
			cur = &chartSection{name: trimmed[1 : len(trimmed)-1]}
			out = append(out, cur)
		case trimmed == "{" && cur != nil && !open:
			open = true
		case trimmed == "}" && open:
			cur, open = nil, false
		case open && trimmed != "":
			cur.lines = append(cur.lines, line)
		}
	}
	return out
}

// ParseChart reads a notes.chart.
func ParseChart(data []byte, opts Options) (*Song, error) {
	src := &chartSource{newline: "\n"}
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
		decoded, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("read UTF-16 chart: %w", err)
		}
		data = decoded
	}
	if rest, ok := bytes.CutPrefix(data, []byte("\ufeff")); ok {
		data, src.bom = rest, true
	}
	if bytes.Contains(data, []byte("\r\n")) {
		src.newline = "\r\n"
	}
	src.sections = splitSections(string(data))
	if src.section("Song") == nil || src.section("SyncTrack") == nil {
		return nil, errors.New("not a chart file: [Song] or [SyncTrack] is missing")
	}

	s := &Song{Format: FormatChart, Resolution: 192, Tracks: map[TrackID]*Track{}, chart: src}
	for _, line := range src.section("Song").lines {
		key, value, _ := strings.Cut(line, "=")
		value = strings.Trim(strings.TrimSpace(value), `"`)
		switch strings.TrimSpace(key) {
		case "Resolution":
			if n, err := strconv.ParseInt(value, 10, 64); err == nil && n > 0 && n <= 1<<16 {
				s.Resolution = n
			}
		case "Offset":
			if f, err := strconv.ParseFloat(value, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				s.Offset = f
			}
		}
	}
	s.HOPOThreshold = hopoThreshold(FormatChart, s.Resolution, opts)
	parseSync(s, src.section("SyncTrack"))
	if events := src.section("Events"); events != nil {
		parseEvents(s, events)
	}
	for _, instrument := range Instruments {
		if instrument == Vocals {
			continue
		}
		for d := Easy; d <= Expert; d++ {
			id := TrackID{instrument, d}
			if section := src.section(chartSectionName(id)); section != nil {
				t := parseTrack(section, id, s.HOPOThreshold)
				if !t.Empty() {
					s.Tracks[id] = t
				}
			}
		}
	}
	return s, nil
}

func parseSync(s *Song, section *chartSection) {
	for _, line := range section.lines {
		e, ok := parseEvent(line)
		if !ok {
			continue
		}
		v := numbers(e.rest)
		switch {
		case e.kind == "B" && len(v) > 0 && v[0] > 0:
			s.Tempos = append(s.Tempos, Tempo{e.tick, v[0]})
		case e.kind == "TS" && len(v) > 0 && v[0] > 0:
			exp := int64(2)
			if len(v) > 1 {
				exp = min(v[1], 6)
			}
			s.TimeSigs = append(s.TimeSigs, TimeSig{e.tick, int(min(v[0], 99)), 1 << exp})
		}
	}
	slices.SortStableFunc(s.Tempos, func(a, b Tempo) int { return cmp.Compare(a.Tick, b.Tick) })
	slices.SortStableFunc(s.TimeSigs, func(a, b TimeSig) int { return cmp.Compare(a.Tick, b.Tick) })
}

func sectionName(text string) (string, bool) {
	for _, prefix := range []string{"section ", "section_", "prc_"} {
		if name, ok := strings.CutPrefix(text, prefix); ok {
			return name, true
		}
	}
	return "", false
}

func parseEvents(s *Song, section *chartSection) {
	var phrase int64 = -1
	endPhrase := func(at int64) {
		if phrase >= 0 && at > phrase {
			s.Vocals.Phrases = append(s.Vocals.Phrases, Span{phrase, at - phrase})
		}
		phrase = -1
	}
	events := make([]event, 0, len(section.lines))
	for _, line := range section.lines {
		if e, ok := parseEvent(line); ok && e.kind == "E" {
			events = append(events, e)
		}
	}
	slices.SortStableFunc(events, func(a, b event) int { return cmp.Compare(a.tick, b.tick) })
	for _, e := range events {
		text := eventText(e.rest)
		if name, ok := sectionName(text); ok {
			s.Sections = append(s.Sections, Section{e.tick, name})
		} else if lyric, ok := strings.CutPrefix(text, "lyric "); ok {
			s.Vocals.Notes = append(s.Vocals.Notes, Note{Tick: e.tick, Lyric: lyric})
		} else if text == "phrase_start" {
			endPhrase(e.tick)
			phrase = e.tick
		} else if text == "phrase_end" {
			endPhrase(e.tick)
		}
	}
}

// drumCymbal maps the marker notes 66 to 68 to their pad.
var drumCymbal = map[int64]int{66: 2, 67: 3, 68: 4}

func parseTrack(section *chartSection, id TrackID, threshold int64) *Track {
	t := &Track{}
	type mark struct {
		tick int64
		n    int64
	}
	var marks []mark
	var events []event
	for _, line := range section.lines {
		if e, ok := parseEvent(line); ok {
			events = append(events, e)
		}
	}
	slices.SortStableFunc(events, func(a, b event) int { return cmp.Compare(a.tick, b.tick) })
	for _, e := range events {
		v := numbers(e.rest)
		switch e.kind {
		case "N":
			if len(v) < 2 {
				continue
			}
			n, length := v[0], v[1]
			if lane, ok := chartLane(id.Instrument, n); ok {
				t.Notes = append(t.Notes, Note{Tick: e.tick, Length: length, Lane: lane})
			} else if id.Instrument == Drums && n == 32 {
				t.Notes = append(t.Notes, Note{Tick: e.tick, Length: length, Lane: LaneKick, DoubleKick: true})
			} else {
				marks = append(marks, mark{e.tick, n})
			}
		case "S":
			if len(v) >= 2 && v[0] == 2 {
				t.StarPower = append(t.StarPower, Span{e.tick, v[1]})
			}
		}
	}
	t.Solos = pairSolos(events)
	SortNotes(t.Notes)
	t.Notes = slices.CompactFunc(t.Notes, func(a, b Note) bool { return a.Tick == b.Tick && a.Lane == b.Lane })
	at := func(tick int64, f func(n *Note)) {
		i, _ := slices.BinarySearchFunc(t.Notes, tick, func(n Note, tick int64) int { return cmp.Compare(n.Tick, tick) })
		for ; i < len(t.Notes) && t.Notes[i].Tick == tick; i++ {
			f(&t.Notes[i])
		}
	}
	if id.Instrument == Drums {
		for _, m := range marks {
			at(m.tick, func(n *Note) {
				switch {
				case drumCymbal[m.n] != 0 && n.Lane == drumCymbal[m.n]:
					n.Cymbal = true
				case m.n >= 34 && m.n <= 38 && n.Lane == int(m.n-33):
					n.Accent = true
				case m.n >= 40 && m.n <= 44 && n.Lane == int(m.n-39):
					n.Ghost = true
				}
			})
		}
		return t
	}
	// The force flag flips what the note would be, so it needs the natural
	// HOPOs first.
	natural := NaturalHOPO(t.Notes, threshold)
	flip := map[int64]bool{}
	for _, m := range marks {
		switch m.n {
		case 5:
			flip[m.tick] = true
		case 6:
			at(m.tick, func(n *Note) { n.Tap = true })
		}
	}
	for i := 0; i < len(t.Notes); {
		tick, hopo := t.Notes[i].Tick, natural[i]
		for ; i < len(t.Notes) && t.Notes[i].Tick == tick; i++ {
			if !flip[tick] {
				continue
			}
			if hopo {
				t.Notes[i].Force = ForceStrum
			} else {
				t.Notes[i].Force = ForceHOPO
			}
		}
	}
	return t
}

// pairSolos matches the solo and soloend events of a sorted track. A solo ends
// on its last note. Events without a partner mean nothing.
func pairSolos(events []event) []Span {
	var out []Span
	start := int64(-1)
	for _, e := range events {
		if e.kind != "E" {
			continue
		}
		switch eventText(e.rest) {
		case "solo":
			start = e.tick
		case "soloend":
			if start >= 0 && e.tick >= start {
				out = append(out, Span{start, e.tick - start + 1})
				start = -1
			}
		}
	}
	return out
}

func chartLane(instrument Instrument, n int64) (int, bool) {
	switch {
	case instrument == Drums:
		return int(n), n <= 5
	case n == 7:
		return LaneOpen, true
	case instrument.GHL():
		// 0 to 2 are white, 3, 4 and 8 black.
		if n <= 4 {
			return int(n), true
		}
		return 5, n == 8
	}
	return int(n), n <= 4
}

func chartNumber(instrument Instrument, lane int) int {
	if instrument.GHL() && lane == 5 {
		return 8
	}
	return lane
}

// Bytes encodes the song in the format it was read from.
func (s *Song) Bytes() ([]byte, error) {
	if s.Format == FormatMIDI {
		return s.midiBytes()
	}
	return s.chartBytes(), nil
}

type chartLine struct {
	tick  int64
	order int
	text  string
}

// merge replaces the lines of a section that drop takes with new ones, keeping
// the others, all ordered by tick.
func (c *chartSection) merge(drop func(event) bool, add []chartLine) {
	var lines []chartLine
	for _, line := range c.lines {
		e, ok := parseEvent(line)
		if !ok {
			lines = append(lines, chartLine{maxTick + 1, 0, line})
			continue
		}
		if !drop(e) {
			lines = append(lines, chartLine{e.tick, 9, line})
		}
	}
	lines = append(lines, add...)
	slices.SortStableFunc(lines, func(a, b chartLine) int {
		return cmp.Or(cmp.Compare(a.tick, b.tick), cmp.Compare(a.order, b.order))
	})
	c.lines = make([]string, len(lines))
	for i, l := range lines {
		c.lines[i] = l.text
	}
}

func line(tick int64, order int, format string, args ...any) chartLine {
	return chartLine{tick, order, fmt.Sprintf("  %d = "+format, append([]any{tick}, args...)...)}
}

func (s *Song) chartBytes() []byte {
	src := s.chart
	if s.Dirty.Sync {
		var add []chartLine
		for _, t := range s.TimeSigs {
			if exp := log2(t.Den); exp == 2 {
				add = append(add, line(t.Tick, 1, "TS %d", t.Num))
			} else {
				add = append(add, line(t.Tick, 1, "TS %d %d", t.Num, exp))
			}
		}
		for _, t := range s.Tempos {
			add = append(add, line(t.Tick, 2, "B %d", t.MilliBPM))
		}
		// Anchors pin a tempo to a time in the editor that made them and are
		// wrong once the tempo map moves.
		src.ensure("SyncTrack").merge(func(e event) bool { return e.kind == "B" || e.kind == "TS" || e.kind == "A" }, add)
	}
	if s.Dirty.Sections || s.Dirty.Vocals {
		var add []chartLine
		if s.Dirty.Sections {
			for _, sec := range s.Sections {
				add = append(add, line(sec.Tick, 2, `E "section %s"`, quoted(sec.Name)))
			}
		}
		if s.Dirty.Vocals {
			for _, p := range s.Vocals.Phrases {
				add = append(add, line(p.Tick, 1, `E "phrase_start"`), line(p.End(), 0, `E "phrase_end"`))
			}
			for _, n := range s.Vocals.Notes {
				add = append(add, line(n.Tick, 3, `E "lyric %s"`, quoted(n.Lyric)))
			}
		}
		src.ensure("Events").merge(func(e event) bool {
			if e.kind != "E" {
				return false
			}
			text := eventText(e.rest)
			if _, ok := sectionName(text); ok {
				return s.Dirty.Sections
			}
			return s.Dirty.Vocals && (strings.HasPrefix(text, "lyric ") || text == "phrase_start" || text == "phrase_end")
		}, add)
	}
	for _, instrument := range Instruments {
		for d := Easy; d <= Expert; d++ {
			id := TrackID{instrument, d}
			if s.Dirty.Tracks[id] && instrument != Vocals {
				s.writeTrack(id)
			}
		}
	}

	var b strings.Builder
	if src.bom {
		b.WriteString("\ufeff")
	}
	for _, section := range src.sections {
		b.WriteString("[" + section.name + "]" + src.newline + "{" + src.newline)
		for _, l := range section.lines {
			b.WriteString(l + src.newline)
		}
		b.WriteString("}" + src.newline)
	}
	return []byte(b.String())
}

// quoted keeps a name from ending its line or its quotes.
func quoted(s string) string {
	return strings.NewReplacer(`"`, "'", "\r", " ", "\n", " ").Replace(s)
}

func log2(n int) int {
	exp := 0
	for n > 1 {
		n >>= 1
		exp++
	}
	return exp
}

func (s *Song) writeTrack(id TrackID) {
	t := s.Track(id)
	name := chartSectionName(id)
	if t.Empty() && s.chart.section(name) == nil {
		return
	}
	SortNotes(t.Notes)
	var add []chartLine
	var natural []bool
	if id.Instrument.Fretted() {
		natural = NaturalHOPO(t.Notes, s.HOPOThreshold)
	}
	for i, n := range t.Notes {
		number := chartNumber(id.Instrument, n.Lane)
		if n.DoubleKick && n.Lane == LaneKick && id.Instrument == Drums {
			number = 32
		}
		add = append(add, line(n.Tick, 1, "N %d %d", number, n.Length))
		if id.Instrument == Drums {
			if n.Cymbal && n.Lane >= 2 && n.Lane <= 4 {
				add = append(add, line(n.Tick, 2, "N %d 0", 64+n.Lane))
			}
			if n.Accent && n.Lane >= 1 && n.Lane <= 5 {
				add = append(add, line(n.Tick, 2, "N %d 0", 33+n.Lane))
			}
			if n.Ghost && n.Lane >= 1 && n.Lane <= 5 {
				add = append(add, line(n.Tick, 2, "N %d 0", 39+n.Lane))
			}
			continue
		}
		if i > 0 && t.Notes[i-1].Tick == n.Tick {
			continue
		}
		if n.Force == ForceHOPO && !natural[i] || n.Force == ForceStrum && natural[i] {
			add = append(add, line(n.Tick, 2, "N 5 0"))
		}
		if n.Tap {
			add = append(add, line(n.Tick, 2, "N 6 0"))
		}
	}
	for _, sp := range t.StarPower {
		add = append(add, line(sp.Tick, 0, "S 2 %d", sp.Length))
	}
	for _, solo := range t.Solos {
		add = append(add, line(solo.Tick, 0, "E solo"), line(solo.Tick+max(solo.Length-1, 0), 3, "E soloend"))
	}
	section := s.chart.ensure(name)
	// Only the solo events that were read as solos are replaced.
	var events []event
	for _, l := range section.lines {
		if e, ok := parseEvent(l); ok {
			events = append(events, e)
		}
	}
	slices.SortStableFunc(events, func(a, b event) int { return cmp.Compare(a.tick, b.tick) })
	solo := map[event]int{}
	for _, span := range pairSolos(events) {
		solo[event{span.Tick, "E", "solo"}]++
		solo[event{span.End() - 1, "E", "soloend"}]++
	}
	section.merge(func(e event) bool {
		switch e.kind {
		case "N":
			v := numbers(e.rest)
			if len(v) < 1 {
				return false
			}
			if id.Instrument == Drums {
				return v[0] <= 5 || v[0] == 32 || v[0] >= 34 && v[0] <= 38 || v[0] >= 40 && v[0] <= 44 || v[0] >= 66 && v[0] <= 68
			}
			return v[0] <= 8
		case "S":
			v := numbers(e.rest)
			return len(v) > 0 && v[0] == 2
		case "E":
			key := event{e.tick, "E", eventText(e.rest)}
			if solo[key] > 0 {
				solo[key]--
				return true
			}
		}
		return false
	}, add)
}
