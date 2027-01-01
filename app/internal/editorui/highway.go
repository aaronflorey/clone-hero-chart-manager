package editorui

import (
	"slices"

	s "github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chart"
)

// lookahead is how many seconds of notes the highway shows.
const lookahead = 1.6

// highway is the view from the fret board, as the games draw it.
type highway struct{ d *doc }

// board maps seconds from the strike line and lanes to the screen.
type board struct {
	center, strike, top, width float32
}

// depth is where a moment is between the strike line, 0, and the far end, 1.
// Far things move slower, as in perspective.
func (b board) depth(dt float64) float32 {
	const bend = 1.4
	z := float32(dt / lookahead)
	return z * (1 + bend) / (1 + bend*z)
}

func (b board) y(f float32) float32     { return b.strike - (b.strike-b.top)*f }
func (b board) scale(f float32) float32 { return 1 - 0.68*f }

// x is a place across the board, u from -0.5 to 0.5.
func (b board) x(u, f float32) float32 { return b.center + u*b.width*b.scale(f) }

func quad(p *ui.Painter, b board, u0, u1, f0, f1 float32, c s.Color) {
	var path ui.Path
	path.MoveTo(b.x(u0, f0), b.y(f0)).LineTo(b.x(u1, f0), b.y(f0)).
		LineTo(b.x(u1, f1), b.y(f1)).LineTo(b.x(u0, f1), b.y(f1)).Close()
	p.FillPath(&path, c)
}

func (h *highway) draw(p *ui.Painter, box ui.Rect) {
	d := h.d
	p.Fill(box, colorPage, 0)
	p.Clip(box, 0, func() {
		if d.ed.Vocals() {
			h.drawLyrics(p, box)
		} else {
			h.drawBoard(p, box)
		}
	})
}

func (h *highway) drawBoard(p *ui.Painter, box ui.Rect) {
	d := h.d
	instrument := d.ed.Track.Instrument
	count := 5
	switch {
	case instrument.GHL():
		count = 3
	case instrument == chart.Drums && !d.fiveLane:
		count = 4
	}
	b := board{
		center: box.X + box.W/2, strike: box.Y + box.H - min(box.H*0.12, 56),
		top: box.Y + box.H*0.08, width: min(box.W*0.92, box.H*1.1),
	}
	width := 1 / float32(count)
	u := func(i int) float32 { return (float32(i)+0.5)*width - 0.5 }
	far := float32(1)
	quad(p, b, -0.5, 0.5, -0.12, far, colorContent)
	for i := 1; i < count; i++ {
		x := float32(i)*width - 0.5
		quad(p, b, x-0.002, x+0.002, -0.12, far, colorBorder)
	}
	quad(p, b, -0.515, -0.5, -0.12, far, colorStrong)
	quad(p, b, 0.5, 0.515, -0.12, far, colorStrong)

	timing := d.ed.Timing()
	now := d.pos.Peek()
	from := max(int64(timing.Tick(now-0.3)), 0)
	to := max(int64(timing.Tick(now+lookahead)), 0)
	for _, line := range chart.Lines(d.ed.Song, from, to) {
		f := b.depth(timing.Seconds(float64(line.Tick)) - now)
		if f < -0.1 {
			continue
		}
		c, thick := colorBorder, float32(0.004)
		if line.Measure > 0 {
			c, thick = colorStrong, 0.008
		}
		quad(p, b, -0.5, 0.5, f, f+thick, c)
	}

	// Where a lane of the chart is on the board, and its color.
	place := func(l int) (int, s.Color, bool) {
		switch {
		case instrument.GHL():
			if l < 3 {
				return l, colorWhite, true
			}
			return l - 3, colorStrong, l < 6
		case instrument == chart.Drums:
			all := lanes(instrument, d.fiveLane)
			i := slices.IndexFunc(all, func(x lane) bool { return x.lane == l })
			if i < 0 || l == chart.LaneKick {
				return 0, colorOrange, false
			}
			return i, all[i].color, true
		}
		colors := []s.Color{colorGreen, colorRed, colorYellow, colorBlue, colorOrange}
		if l > 4 {
			return 0, colorPurple, false
		}
		return l, colors[l], true
	}

	notes := d.ed.Notes()
	var hopo []bool
	if instrument.Fretted() {
		hopo = chart.HOPOs(notes, d.ed.Song.HOPOThreshold)
	}
	phrases := d.ed.Phrases()
	playing := d.playing.Peek()
	lit := map[int]s.Color{}
	// Far notes first, so that the near ones lie over them.
	for i := len(notes) - 1; i >= 0; i-- {
		n := notes[i]
		if n.Tick > to {
			continue
		}
		at := timing.Seconds(float64(n.Tick)) - now
		end := at
		if n.Length > 0 {
			end = timing.Seconds(float64(n.Tick+n.Length)) - now
		}
		if end < -0.25 {
			continue
		}
		col, color, onLane := place(n.Lane)
		star := slices.ContainsFunc(phrases, func(sp chart.Span) bool { return n.Tick >= sp.Tick && n.Tick < sp.End() })
		if star {
			color = colorStar
		}
		if playing && at <= 0 && at > -0.09 {
			if onLane {
				lit[col] = color
			} else {
				for c := range count {
					lit[c] = color
				}
			}
		}
		// A note leaves the board as it is hit; its sustain burns down.
		if playing && at < 0 {
			at = 0
			if n.Length == 0 || end <= 0 {
				continue
			}
		}
		f := b.depth(at)
		if n.Length > 0 {
			tail := b.depth(min(end, lookahead))
			if tail > f {
				if onLane {
					quad(p, b, u(col)-width*0.11, u(col)+width*0.11, f, tail, withAlpha(color, 0.7))
				} else {
					quad(p, b, -0.3, 0.3, f, tail, withAlpha(color, 0.3))
				}
			}
		}
		if at > lookahead || at < -0.25 {
			continue
		}
		scale := b.scale(f)
		y := b.y(f)
		if !onLane {
			// The kick and the open note span the board.
			thick := 9 * scale
			bar := ui.Rect{X: b.x(-0.5, f), Y: y - thick/2, W: b.width * scale, H: thick}
			p.Fill(bar, color, thick/2)
			if n.DoubleKick {
				p.Border(bar, colorWhite, 1.5, thick/2)
			}
			continue
		}
		w := width * b.width * scale * 0.78
		height := w * 0.45
		x := b.x(u(col), f)
		gem := ui.Rect{X: x - w/2, Y: y - height/2, W: w, H: height}
		if instrument == chart.Drums && !n.Cymbal {
			gem = ui.Rect{X: x - w/2, Y: y - height*0.32, W: w, H: height * 0.64}
		}
		radius := gem.H / 2
		if instrument == chart.Drums && !n.Cymbal {
			radius = 3 * scale
		}
		if instrument.GHL() {
			radius = 3 * scale
		}
		if n.Ghost {
			color = withAlpha(color, 0.45)
		}
		p.Fill(gem, color, radius)
		p.Border(gem, colorPage, 1.5*scale, radius)
		core := ui.Rect{X: x - w*0.24, Y: gem.Y + gem.H*0.24, W: w * 0.48, H: gem.H * 0.52}
		switch {
		case n.Tap:
			p.Fill(core, colorPage, core.H/2)
			p.Border(core, colorPurple, 2*scale, core.H/2)
		case hopo != nil && hopo[i]:
			p.Fill(core, colorWhite, core.H/2)
		case instrument != chart.Drums:
			p.Fill(core, withAlpha(colorPage, 0.55), core.H/2)
		}
		if n.Accent {
			p.Border(ui.Rect{X: gem.X - 2, Y: gem.Y - 2, W: gem.W + 4, H: gem.H + 4}, colorWhite, 2*scale, radius+2)
		}
	}

	// The strike line and its frets.
	quad(p, b, -0.5, 0.5, -0.006, 0.006, colorText)
	for i := range count {
		w := width * b.width * 0.78
		x := b.x(u(i), 0)
		fret := ui.Rect{X: x - w/2, Y: b.strike - w*0.2, W: w, H: w * 0.4}
		_, color, _ := place(i)
		if instrument == chart.Drums {
			color = lanes(instrument, d.fiveLane)[i].color
		}
		if c, ok := lit[i]; ok {
			p.Fill(fret, c, fret.H/2)
		}
		p.Border(fret, color, 3, fret.H/2)
	}
}

// drawLyrics shows the sung words around the position, a line for each phrase.
func (h *highway) drawLyrics(p *ui.Painter, box ui.Rect) {
	d := h.d
	song := d.ed.Song
	tick := int64(d.ed.Timing().Tick(d.pos.Peek()))
	notes := song.Vocals.Notes
	phrases := song.Vocals.Phrases
	first := slices.IndexFunc(phrases, func(sp chart.Span) bool { return sp.End() > tick })
	if first < 0 {
		return
	}
	y := box.Y + box.H*0.3
	for k := first; k < min(first+3, len(phrases)); k++ {
		phrase := phrases[k]
		size := float32(15)
		if k == first {
			size = 24
		}
		x, line := box.X+16, y
		for _, n := range notes {
			if n.Tick < phrase.Tick || n.Tick >= phrase.End() {
				continue
			}
			c := colorDim
			if n.Tick <= tick {
				c = colorAccent
			}
			layout := p.ShapeText(plain(n.Lyric), s.Of(s.FontSize(float64(size)), s.NoWrap(true)), 0)
			if x+layout.Width > box.X+box.W-16 {
				x, line = box.X+16, line+size*1.4
			}
			p.Text(layout, x, line, c)
			x += layout.Width + size*0.3
		}
		y = line + size*2
	}
}
