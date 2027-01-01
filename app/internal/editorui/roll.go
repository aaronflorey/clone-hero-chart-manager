package editorui

import (
	"math"
	"slices"
	"strconv"

	s "github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chart"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/editor"
)

const (
	gutter      = 64
	rulerHeight = 40
	waveHeight  = 48
	header      = rulerHeight + waveHeight
	// gemWidth is the width of a note on the grid.
	gemWidth = 11
)

type dragKind int

const (
	dragNone dragKind = iota
	// dragPan scrubs through the song from the ruler or the waveform.
	dragPan
	// dragEmpty is a press on an empty spot: a click adds a note, a drag
	// selects a box.
	dragEmpty
	dragBox
	dragMove
	dragSustain
)

type drag struct {
	kind           dragKind
	x, y           float32
	toX, toY       float32
	add            bool
	moved          bool
	startPos       float64
	grabbed        chart.Note
	ticks          int64
	rows           int
	selectOnlyThis bool
}

// roll is the note grid: time runs to the right and the lanes are rows. The
// playhead stays put and the song moves under it.
type roll struct {
	d    *doc
	w, h float32
	drag drag
}

func (r *roll) lanes() []lane { return lanes(r.d.ed.Track.Instrument, r.d.fiveLane) }

func (r *roll) laneOrder() []int {
	var out []int
	for _, l := range r.lanes() {
		out = append(out, l.lane)
	}
	return out
}

func (r *roll) playheadX() float32 { return gutter + (r.w-gutter)*0.2 }

func (r *roll) xOfSeconds(t float64) float32 {
	return r.playheadX() + float32((t-r.d.pos.Peek())*r.d.zoom.Peek())
}

func (r *roll) secondsAt(x float32) float64 {
	return r.d.pos.Peek() + float64(x-r.playheadX())/r.d.zoom.Peek()
}

func (r *roll) xOfTick(tick int64) float32 {
	return r.xOfSeconds(r.d.ed.Timing().Seconds(float64(tick)))
}

func (r *roll) tickAt(x float32) float64 { return r.d.ed.Timing().Tick(r.secondsAt(x)) }

func (r *roll) rowHeight() float32 { return max((r.h-header)/float32(len(r.lanes())), 1) }

func (r *roll) rowAt(y float32) int {
	return min(max(int((y-header)/r.rowHeight()), 0), len(r.lanes())-1)
}

// hit finds the note under a point, and whether the point is on the handle
// that drags its sustain.
func (r *roll) hit(x, y float32) (note chart.Note, sustain, ok bool) {
	if y < header {
		return chart.Note{}, false, false
	}
	want := r.lanes()[r.rowAt(y)].lane
	vocals := r.d.ed.Vocals()
	notes := r.d.ed.Notes()
	// The notes drawn last lie on top.
	for i := len(notes) - 1; i >= 0; i-- {
		n := notes[i]
		if n.Lane != want && (!vocals || r.d.ed.Song.Format != chart.FormatChart) {
			continue
		}
		left := r.xOfTick(n.Tick)
		right := left
		if n.Length > 0 {
			right = r.xOfTick(n.Tick + n.Length)
		}
		end := max(right, left+gemWidth/2)
		switch {
		case x >= left-gemWidth/2-2 && x <= left+gemWidth/2+1:
			return n, false, true
		case x > end-4 && x <= end+8:
			return n, true, true
		case x > left && x <= end-4:
			return n, false, true
		}
	}
	return chart.Note{}, false, false
}

func (r *roll) pointer(ev ui.PointerEvent) {
	d := r.d
	switch ev.Kind {
	case ui.PointerPress:
		r.drag = drag{x: ev.X, y: ev.Y, toX: ev.X, toY: ev.Y, startPos: d.pos.Peek()}
		if ev.X < gutter {
			return
		}
		if ev.Y < header {
			if ev.Button == 0 {
				r.drag.kind = dragPan
			}
			return
		}
		note, sustain, ok := r.hit(ev.X, ev.Y)
		key := editor.Key{Tick: note.Tick, Lane: note.Lane}
		switch {
		case ev.Button == 1 && ok:
			d.ed.Delete(key)
		case ev.Button != 0:
			return
		case ok && ev.Mods&ui.Shift != 0:
			if d.ed.Selected(note) {
				d.ed.Deselect(key)
			} else {
				d.ed.Select([]editor.Key{key}, true)
			}
		case ok:
			if !d.ed.Selected(note) {
				d.ed.Select([]editor.Key{key}, false)
			} else {
				r.drag.selectOnlyThis = true
			}
			r.drag.kind, r.drag.grabbed = dragMove, note
			if sustain || ev.Mods&ui.Alt != 0 {
				r.drag.kind = dragSustain
			}
		default:
			r.drag.kind, r.drag.add = dragEmpty, ev.Mods&(ui.Shift|ui.Cmd) != 0
		}
		d.changed()
	case ui.PointerMove:
		if r.drag.kind == dragNone {
			return
		}
		r.drag.toX, r.drag.toY = ev.X, ev.Y
		r.drag.moved = r.drag.moved || math.Hypot(float64(ev.X-r.drag.x), float64(ev.Y-r.drag.y)) > 4
		if !r.drag.moved {
			return
		}
		switch r.drag.kind {
		case dragPan:
			d.seek(r.drag.startPos - float64(ev.X-r.drag.x)/d.zoom.Peek())
		case dragEmpty:
			r.drag.kind = dragBox
		case dragMove:
			g := r.drag.grabbed
			at := r.tickAt(r.xOfTick(g.Tick) + ev.X - r.drag.x)
			r.drag.ticks = d.snapTick(at) - g.Tick
			// A small sideways wobble while changing lanes keeps the time.
			if math.Abs(float64(ev.X-r.drag.x)) < 6 {
				r.drag.ticks = 0
			}
			r.drag.rows = r.rowAt(ev.Y) - r.rowAt(r.drag.y)
		case dragSustain:
			g := r.drag.grabbed
			r.drag.ticks = max(d.snapTick(r.tickAt(ev.X))-g.Tick, 0) - g.Length
		}
		d.changed()
	case ui.PointerRelease:
		dr := r.drag
		r.drag = drag{}
		switch dr.kind {
		case dragPan:
			if !dr.moved {
				d.seek(d.ed.Timing().Seconds(float64(d.snapTick(r.tickAt(ev.X)))))
			}
		case dragEmpty:
			r.add(dr.x, dr.y)
		case dragBox:
			from, to := r.tickAt(min(dr.x, dr.toX)), r.tickAt(max(dr.x, dr.toX))
			low, high := r.rowAt(min(dr.y, dr.toY)), r.rowAt(max(dr.y, dr.toY))
			rows := r.laneOrder()[low : high+1]
			chartVocals := d.ed.Vocals() && d.ed.Song.Format == chart.FormatChart
			d.ed.SelectRange(int64(math.Ceil(from)), int64(math.Floor(to)),
				func(l int) bool { return chartVocals || slices.Contains(rows, l) }, dr.add)
		case dragMove:
			if dr.moved {
				d.ed.Move(dr.ticks, dr.rows, r.laneOrder())
			} else if dr.selectOnlyThis {
				d.ed.Select([]editor.Key{{Tick: dr.grabbed.Tick, Lane: dr.grabbed.Lane}}, false)
			}
		case dragSustain:
			if dr.moved {
				d.ed.Stretch(dr.ticks)
			}
		}
		d.changed()
	case ui.PointerCancel:
		r.drag = drag{}
		d.changed()
	}
}

// add places a note where the grid was clicked.
func (r *roll) add(x, y float32) {
	d := r.d
	tick := d.snapTick(r.tickAt(x))
	n := chart.Note{Tick: tick, Lane: r.lanes()[r.rowAt(y)].lane}
	switch {
	case d.ed.Vocals():
		if d.ed.Song.Format == chart.FormatChart {
			n.Lane, n.Lyric = 0, "la"
		} else {
			n.Length, n.Lyric = d.step(), "la"
		}
	case d.ed.Track.Instrument == chart.Drums:
		// Pro drums read yellow, blue and green as cymbals unless told.
		n.Cymbal = !d.fiveLane && n.Lane >= 2 && n.Lane <= 4
	}
	d.ed.Add(n)
}

func (r *roll) scroll(ev ui.ScrollEvent) bool {
	dx, dy := ev.Distance()
	if ev.Mods&(ui.Ctrl|ui.Cmd) != 0 {
		r.d.zoom.Set(min(max(r.d.zoom.Peek()*math.Pow(1.0015, float64(-dy)), 40), 1600))
		return true
	}
	if math.Abs(float64(dx)) < math.Abs(float64(dy)) {
		dx = dy
	}
	r.d.seek(r.d.pos.Peek() + float64(dx)/r.d.zoom.Peek())
	return true
}

func text(p *ui.Painter, str string, x, y, size float32, c s.Color) {
	p.Text(p.ShapeText(str, s.Of(s.FontSize(float64(size)), s.NoWrap(true)), 0), x, y, c)
}

func withAlpha(c s.Color, a float32) s.Color { return c.Alpha(a) }

func (r *roll) draw(p *ui.Painter, box ui.Rect) {
	r.w, r.h = box.W, box.H
	d := r.d
	p.Fill(box, colorContent, 0)
	all := r.lanes()
	row := r.rowHeight()
	vocals := d.ed.Vocals()
	for i, l := range all {
		y := box.Y + header + float32(i)*row
		shade := i%2 == 1
		if vocals {
			// The black keys of a piano are darker.
			shade = slices.Contains([]int{1, 3, 6, 8, 10}, l.lane%12)
		}
		if shade {
			p.Fill(ui.Rect{X: box.X, Y: y, W: box.W, H: row}, colorRow, 0)
		}
	}
	p.Clip(ui.Rect{X: box.X + gutter, Y: box.Y, W: box.W - gutter, H: box.H}, 0, func() {
		r.drawTime(p, box)
		r.drawNotes(p, box)
		if r.drag.kind == dragBox {
			sel := ui.Rect{
				X: box.X + min(r.drag.x, r.drag.toX), Y: box.Y + min(r.drag.y, r.drag.toY),
				W: float32(math.Abs(float64(r.drag.toX - r.drag.x))), H: float32(math.Abs(float64(r.drag.toY - r.drag.y))),
			}
			p.Fill(sel, withAlpha(colorAccent, 0.15), 2)
			p.Border(sel, colorAccent, 1, 2)
		}
		x := box.X + r.playheadX()
		p.Line(x, box.Y, x, box.Y+box.H, 2, colorWhite)
	})
	p.Fill(ui.Rect{X: box.X, Y: box.Y, W: gutter, H: box.H}, colorSide, 0)
	for i, l := range all {
		y := box.Y + header + float32(i)*row
		if !vocals {
			p.Fill(ui.Rect{X: box.X + 6, Y: y + row/2 - 4, W: 8, H: 8}, l.color, 4)
		}
		if l.name != "" {
			size := min(max(row*0.6, 9), 11)
			text(p, l.name, box.X+18, y+row/2-size*0.65, size, colorDim)
		}
	}
	p.Line(box.X, box.Y+header, box.X+box.W, box.Y+header, 1, colorStrong)
}

// drawTime draws what belongs to times: the grid, ruler, waveform and spans.
func (r *roll) drawTime(p *ui.Painter, box ui.Rect) {
	d := r.d
	song := d.ed.Song
	from := max(int64(r.tickAt(gutter)), 0)
	to := max(int64(r.tickAt(r.w)), 0) + 1

	for _, span := range d.ed.Phrases() {
		if span.End() >= from && span.Tick <= to {
			x0, x1 := box.X+r.xOfTick(span.Tick), box.X+r.xOfTick(span.End())
			if d.ed.Vocals() {
				p.Fill(ui.Rect{X: x0, Y: box.Y + header, W: 2, H: box.H - header}, withAlpha(colorStar, 0.5), 0)
				p.Fill(ui.Rect{X: x0, Y: box.Y + header, W: x1 - x0 - 2, H: 3}, colorStar, 0)
				continue
			}
			p.Fill(ui.Rect{X: x0, Y: box.Y + header, W: x1 - x0, H: box.H - header}, withAlpha(colorStar, 0.09), 0)
			p.Fill(ui.Rect{X: x0, Y: box.Y + header, W: x1 - x0, H: 3}, colorStar, 0)
		}
	}
	for _, span := range d.ed.Solos() {
		if span.End() >= from && span.Tick <= to {
			x0, x1 := box.X+r.xOfTick(span.Tick), box.X+r.xOfTick(span.End())
			p.Fill(ui.Rect{X: x0, Y: box.Y + box.H - 4, W: max(x1-x0, 3), H: 4}, colorSolo, 0)
		}
	}

	// Grid steps, while they are far enough apart to see.
	if step := d.step(); r.xOfTick(from+step)-r.xOfTick(from) > 7 {
		for tick := d.snapTick(float64(from)); tick <= to; tick += step {
			x := box.X + r.xOfTick(tick)
			p.Line(x, box.Y+header, x, box.Y+box.H, 1, withAlpha(colorBorder, 0.6))
		}
	}
	for _, line := range chart.Lines(song, from, to) {
		x := box.X + r.xOfTick(line.Tick)
		if line.Measure > 0 {
			p.Line(x, box.Y+22, x, box.Y+box.H, 1.5, colorStrong)
			text(p, strconv.Itoa(line.Measure), x+3, box.Y+23, 10, colorDim)
		} else {
			p.Line(x, box.Y+header, x, box.Y+box.H, 1, colorBorder)
		}
	}

	// The waveform, a column for each pixel.
	if len(d.waveform) > 0 {
		mid := box.Y + rulerHeight + waveHeight/2
		for x := float32(gutter); x < r.w; x += 2 {
			i := int((r.secondsAt(x) + d.player.offset) * peaksPerSecond)
			j := max(int((r.secondsAt(x+2)+d.player.offset)*peaksPerSecond), i+1)
			if i < 0 || i >= len(d.waveform) {
				continue
			}
			var low, high float32
			for _, peak := range d.waveform[i:min(j, len(d.waveform))] {
				low, high = min(low, peak.Min), max(high, peak.Max)
			}
			top := mid - min(high, 1)*waveHeight*0.48
			p.Fill(ui.Rect{X: box.X + x, Y: top, W: 1.5, H: max((min(high, 1)-max(low, -1))*waveHeight*0.48, 1)}, withAlpha(colorAccent, 0.55), 0)
		}
	}

	for _, t := range song.Tempos {
		if t.Tick >= from-song.Resolution*4 && t.Tick <= to {
			label := strconv.FormatFloat(float64(t.MilliBPM)/1000, 'f', -1, 64)
			text(p, "♩"+label, box.X+r.xOfTick(t.Tick)+3, box.Y+rulerHeight+1, 10, colorWarn)
		}
	}
	for _, sig := range song.TimeSigs {
		if sig.Tick >= from-song.Resolution*4 && sig.Tick <= to {
			text(p, strconv.Itoa(sig.Num)+"/"+strconv.Itoa(sig.Den), box.X+r.xOfTick(sig.Tick)+3, box.Y+rulerHeight+waveHeight-13, 10, colorWarn)
		}
	}
	for i, sec := range song.Sections {
		next := int64(math.MaxInt32)
		if i+1 < len(song.Sections) {
			next = song.Sections[i+1].Tick
		}
		if next < from || sec.Tick > to {
			continue
		}
		// The name of the current section stays at the left edge.
		x := max(box.X+r.xOfTick(sec.Tick), box.X+gutter)
		p.Line(box.X+r.xOfTick(sec.Tick), box.Y, box.X+r.xOfTick(sec.Tick), box.Y+20, 2, colorAccent)
		text(p, plain(sec.Name), x+5, box.Y+3, 11, colorText)
	}
}

func (r *roll) drawNotes(p *ui.Painter, box ui.Rect) {
	d := r.d
	all := r.lanes()
	row := r.rowHeight()
	rowOf := map[int]int{}
	for i, l := range all {
		rowOf[l.lane] = i
	}
	notes := d.ed.Notes()
	vocals := d.ed.Vocals()
	chartVocals := vocals && d.ed.Song.Format == chart.FormatChart
	var hopo []bool
	if !vocals && d.ed.Track.Instrument.Fretted() {
		hopo = chart.HOPOs(notes, d.ed.Song.HOPOThreshold)
	}
	order := r.laneOrder()
	phrases := d.ed.Phrases()
	// Where the last lyric of each height ends, so that words do not pile up.
	var taken [6]float32
	for i, n := range notes {
		selected := d.ed.Selected(n)
		// A dragged selection shows where it will land.
		if selected && r.drag.moved {
			switch r.drag.kind {
			case dragMove:
				if at := slices.Index(order, n.Lane); at >= 0 {
					n.Lane = order[min(max(at+r.drag.rows, 0), len(order)-1)]
				}
				n.Tick = max(n.Tick+r.drag.ticks, 0)
			case dragSustain:
				n.Length = max(n.Length+r.drag.ticks, 0)
			}
		}
		x := box.X + r.xOfTick(n.Tick)
		end := x
		if n.Length > 0 {
			end = box.X + r.xOfTick(n.Tick+n.Length)
		}
		if end < box.X+gutter-40 || x > box.X+box.W+20 {
			continue
		}
		at, ok := rowOf[n.Lane]
		if chartVocals {
			at, ok = len(all)/2, true
		}
		if !ok {
			continue
		}
		color := all[at].color
		if slices.ContainsFunc(phrases, func(sp chart.Span) bool { return n.Tick >= sp.Tick && n.Tick < sp.End() }) && !vocals {
			color = colorStar
		}
		mid := box.Y + header + float32(at)*row + row/2
		height := max(min(row*0.72, 30), 5)

		if vocals {
			w := max(end-x, 6)
			gem := ui.Rect{X: x, Y: mid - height/2, W: w, H: height}
			p.Fill(gem, color, 3)
			if selected {
				p.Border(gem, colorWhite, 2, 3)
			}
			label := p.ShapeText(plain(n.Lyric), s.Of(s.FontSize(11), s.NoWrap(true)), 0)
			if !chartVocals {
				p.Text(label, x+1, mid-height/2-13, colorText)
				continue
			}
			for k := range taken {
				if x >= taken[k] {
					p.Text(label, x, mid-height/2-14-float32(k)*14, colorText)
					taken[k] = x + label.Width + 4
					break
				}
			}
			continue
		}

		if n.Length > 0 {
			p.Fill(ui.Rect{X: x, Y: mid - 3, W: end - x, H: 6}, withAlpha(color, 0.75), 3)
		}
		gem := ui.Rect{X: x - gemWidth/2, Y: mid - height/2, W: gemWidth, H: height}
		radius := float32(3)
		if d.ed.Track.Instrument == chart.Drums {
			if n.Accent {
				gem.Y, gem.H = gem.Y-3, gem.H+6
			}
			if n.Ghost {
				color = withAlpha(color, 0.4)
			}
			if n.Cymbal {
				size := min(height, 18)
				gem = ui.Rect{X: x - size/2, Y: mid - size/2, W: size, H: size}
				radius = size / 2
			}
		}
		p.Fill(gem, color, radius)
		switch {
		case n.Tap:
			p.Fill(ui.Rect{X: gem.X + 3, Y: gem.Y + 3, W: gem.W - 6, H: gem.H - 6}, colorPage, radius)
		case hopo != nil && hopo[i]:
			p.Fill(ui.Rect{X: x - 2, Y: mid - height/4, W: 4, H: height / 2}, colorWhite, 2)
		}
		if n.DoubleKick {
			text(p, "2x", x+8, mid-7, 10, colorText)
		}
		if selected {
			p.Border(ui.Rect{X: gem.X - 2, Y: gem.Y - 2, W: gem.W + 4, H: gem.H + 4}, colorWhite, 2, radius+2)
		}
	}
}
