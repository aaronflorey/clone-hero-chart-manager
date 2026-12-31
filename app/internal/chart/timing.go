package chart

import "sort"

// Timing converts between ticks and seconds of a song's tempo map.
type Timing struct {
	resolution float64
	ticks      []int64
	seconds    []float64
	bpm        []float64
}

// NewTiming reads the tempo map as it is now; make a new one after it changes.
func NewTiming(s *Song) *Timing {
	t := &Timing{resolution: float64(s.Resolution)}
	at, secs, bpm := int64(0), 0.0, 120.0
	push := func() {
		t.ticks = append(t.ticks, at)
		t.seconds = append(t.seconds, secs)
		t.bpm = append(t.bpm, bpm)
	}
	push()
	for _, tempo := range s.Tempos {
		if tempo.MilliBPM <= 0 {
			continue
		}
		secs += float64(tempo.Tick-at) / t.resolution * 60 / bpm
		at, bpm = tempo.Tick, float64(tempo.MilliBPM)/1000
		push()
	}
	return t
}

// Seconds is the time of a tick.
func (t *Timing) Seconds(tick float64) float64 {
	i := max(sort.Search(len(t.ticks), func(i int) bool { return float64(t.ticks[i]) > tick })-1, 0)
	return t.seconds[i] + (tick-float64(t.ticks[i]))/t.resolution*60/t.bpm[i]
}

// Tick is the tick at a time, with its fraction.
func (t *Timing) Tick(seconds float64) float64 {
	i := max(sort.Search(len(t.seconds), func(i int) bool { return t.seconds[i] > seconds })-1, 0)
	return float64(t.ticks[i]) + (seconds-t.seconds[i])*t.bpm[i]/60*t.resolution
}

// Line is a beat line of the grid.
type Line struct {
	Tick int64
	// Measure is the number of the measure the line starts, 0 for other beats.
	Measure int
}

// Lines lists the beat lines from tick from to tick to.
func Lines(s *Song, from, to int64) []Line {
	var out []Line
	sigs := s.TimeSigs
	if len(sigs) == 0 || sigs[0].Tick > 0 {
		sigs = append([]TimeSig{{0, 4, 4}}, sigs...)
	}
	// The measures before the current signature, a cut off one counting as one.
	measures := int64(0)
	for i, sig := range sigs {
		beat := max(s.Resolution*4/int64(max(sig.Den, 1)), 1)
		num := int64(max(sig.Num, 1))
		end := to + 1
		if i+1 < len(sigs) {
			end = min(end, sigs[i+1].Tick)
		}
		n := max((from-sig.Tick+beat-1)/beat, 0)
		for tick := sig.Tick + n*beat; tick < end; tick, n = tick+beat, n+1 {
			line := Line{Tick: tick}
			if n%num == 0 {
				line.Measure = int(measures + n/num + 1)
			}
			out = append(out, line)
		}
		if i+1 >= len(sigs) || sigs[i+1].Tick > to {
			break
		}
		measures += (sigs[i+1].Tick - sig.Tick + beat*num - 1) / (beat * num)
	}
	return out
}
