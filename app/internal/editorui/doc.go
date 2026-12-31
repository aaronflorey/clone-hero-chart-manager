package editorui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo/audio"
	"github.com/auron-labs/mygo/ui"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chart"
)

// The clicks that can play along.
const (
	clicksOff = iota
	clicksNotes
	clicksBeats
)

// doc is the state of the view of one session.
type doc struct {
	*session
	player *player

	// rev changes with the song and the selection, and pos is the position in
	// seconds of the chart: what is drawn follows both.
	rev      *ui.Signal[int]
	pos      *ui.Signal[float64]
	playing  *ui.Signal[bool]
	zoom     *ui.Signal[float64]
	snap     *ui.Signal[string]
	clicks   *ui.Signal[int]
	fiveLane bool

	// loop runs while the song plays.
	loop *ui.FrameLoop
	// waveform holds the peaks of the longest stem, peaksPerSecond of them
	// for each second, once they are read.
	waveform []audio.Peak
	// end is the last tick of any note.
	end int64
	// counted is the revision end and the clicks were last worked out at.
	counted int
}

const peaksPerSecond = 100

// snaps are the grid steps, as fractions of a whole note.
var snaps = []string{"1/4", "1/8", "1/12", "1/16", "1/24", "1/32", "1/48", "1/64"}

func newDoc(sess *session) *doc {
	d := &doc{
		session: sess,
		player:  newPlayer(sess.folder, sess.stems, sess.offset()),
		rev:     ui.NewSignal(0),
		pos:     ui.NewSignal(0.0),
		playing: ui.NewSignal(false),
		zoom:    ui.NewSignal(220.0),
		snap:    ui.NewSignal("1/16"),
		clicks:  ui.NewSignal(clicksOff),
		counted: -1,
	}
	d.fiveLane = sess.ini.FiveLane || d.usesFifthPad()
	// The view is being made, which may not write signals.
	d.recount()
	return d
}

func (d *doc) usesFifthPad() bool {
	for id, t := range d.ed.Song.Tracks {
		if id.Instrument == chart.Drums && slices.ContainsFunc(t.Notes, func(n chart.Note) bool { return n.Lane == 5 }) {
			return true
		}
	}
	return false
}

// changed redraws after an edit or a change of the selection.
func (d *doc) changed() {
	d.recount()
	d.rev.Set(d.rev.Peek() + 1)
}

// recount works out what follows from the notes.
func (d *doc) recount() {
	if d.counted != d.ed.Revision() {
		d.counted = d.ed.Revision()
		d.end = 0
		for _, t := range d.ed.Song.Tracks {
			if n := len(t.Notes); n > 0 {
				d.end = max(d.end, t.Notes[n-1].Tick+t.Notes[n-1].Length)
			}
		}
		if n := len(d.ed.Song.Vocals.Notes); n > 0 {
			d.end = max(d.end, d.ed.Song.Vocals.Notes[n-1].Tick)
		}
	}
	d.updateClicks()
}

func (d *doc) updateClicks() {
	var times []float64
	timing := d.ed.Timing()
	switch d.clicks.Peek() {
	case clicksNotes:
		last := int64(-1)
		for _, n := range d.ed.Notes() {
			if n.Tick != last {
				times, last = append(times, timing.Seconds(float64(n.Tick))), n.Tick
			}
		}
	case clicksBeats:
		for _, line := range chart.Lines(d.ed.Song, 0, int64(timing.Tick(d.duration()))) {
			times = append(times, timing.Seconds(float64(line.Tick)))
		}
	}
	d.player.setClicks(times)
}

// duration is how long the song is, in seconds of the chart.
func (d *doc) duration() float64 {
	return max(d.player.duration-d.player.offset, d.ed.Timing().Seconds(float64(d.end))+2, 10)
}

// step is the grid step in ticks.
func (d *doc) step() int64 {
	div, err := strconv.ParseInt(strings.TrimPrefix(d.snap.Peek(), "1/"), 10, 64)
	if err != nil {
		div = 16
	}
	return max(d.ed.Song.Resolution*4/max(div, 1), 1)
}

// snapTick is the nearest grid line to a tick. The grid starts again at each
// time signature.
func (d *doc) snapTick(tick float64) int64 {
	base := int64(0)
	for _, sig := range d.ed.Song.TimeSigs {
		if float64(sig.Tick) <= tick {
			base = sig.Tick
		}
	}
	step := float64(d.step())
	return max(base+int64(math.Round((tick-float64(base))/step)*step), 0)
}

// cursor is the grid line at the position.
func (d *doc) cursor() int64 { return d.snapTick(d.ed.Timing().Tick(d.pos.Peek())) }

func (d *doc) seek(seconds float64) {
	d.player.seek(min(max(seconds, 0), d.duration()))
	d.pos.Set(d.player.position)
}

// stepBy moves the position by grid steps.
func (d *doc) stepBy(n int) {
	tick := d.ed.Timing().Tick(d.pos.Peek())
	at := d.snapTick(tick)
	// A position between lines first goes to the line on that side.
	if n > 0 && float64(at) > tick+1 {
		n--
	}
	if n < 0 && float64(at) < tick-1 {
		n++
	}
	d.seek(d.ed.Timing().Seconds(float64(max(at+int64(n)*d.step(), 0))))
}

func (d *doc) togglePlay() {
	if d.player.playing {
		d.stop()
		return
	}
	if d.pos.Peek() >= d.duration()-0.05 {
		d.seek(0)
	}
	d.player.play(time.Now())
	d.playing.Set(true)
	d.loop.Start()
}

func (d *doc) stop() {
	d.player.pause()
	d.playing.Set(false)
}

// frame follows the playing song and reports whether to go on.
func (d *doc) frame() bool {
	if !d.player.playing {
		return false
	}
	at := d.player.advance(time.Now())
	if at >= d.duration() {
		d.stop()
		at = d.duration()
	}
	d.pos.Set(at)
	return d.player.playing
}

// position formats the position as measure, beat and time.
func (d *doc) position() string {
	seconds := d.pos.Get()
	tick := int64(d.ed.Timing().Tick(seconds) + 0.5)
	measure, beat := 1, 1
	// The last measure line at or before the tick is at most one measure back.
	for _, line := range chart.Lines(d.ed.Song, max(tick-d.ed.Song.Resolution*4*100, 0), tick) {
		if line.Measure > 0 {
			measure, beat = line.Measure, 1
		} else {
			beat++
		}
	}
	return fmt.Sprintf("%d.%d  ·  %d:%05.2f", measure, beat, int(seconds)/60, math.Mod(seconds, 60))
}
