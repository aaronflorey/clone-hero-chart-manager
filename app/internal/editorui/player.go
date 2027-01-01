package editorui

import (
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	mygoaudio "github.com/auron-labs/mygo/audio"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/audio"
)

const clickRate = 44100

// clickTrack is a sound made as it plays: a tick at each time of a list. It
// goes through the mixer with the stems, so it stays in step at any speed.
type clickTrack struct {
	// times are frames, sorted.
	times atomic.Pointer[[]int64]
	pos   int64
	len   int64
}

func (c *clickTrack) SampleRate() int { return clickRate }
func (c *clickTrack) Channels() int   { return 1 }
func (c *clickTrack) Len() int64      { return c.len }

func (c *clickTrack) SetPosition(frame int64) error {
	c.pos = frame
	return nil
}

func (c *clickTrack) Read(dst []float32) (int, error) {
	if c.pos >= c.len {
		return 0, io.EOF
	}
	n := int(min(int64(len(dst)), c.len-c.pos))
	clear(dst[:n])
	const length = clickRate / 40 // 25 ms
	if times := c.times.Load(); times != nil {
		i, _ := slices.BinarySearch(*times, c.pos-length)
		for ; i < len(*times) && (*times)[i] < c.pos+int64(n); i++ {
			start := (*times)[i]
			for f := max(start, c.pos); f < min(start+length, c.pos+int64(n)); f++ {
				at := float64(f - start)
				dst[f-c.pos] = float32(0.6 * math.Exp(-at/150) * math.Sin(2*math.Pi*1800*at/clickRate))
			}
		}
	}
	c.pos += int64(n)
	return n, nil
}

// safeDecoder ends a damaged file where a decoder would panic on it.
type safeDecoder struct{ mygoaudio.Decoder }

func (d safeDecoder) Read(dst []float32) (n int, err error) {
	defer func() {
		if p := recover(); p != nil {
			slog.Warn("damaged audio", "panic", p)
			n, err = 0, io.EOF
		}
	}()
	return d.Decoder.Read(dst)
}

type stem struct {
	name   string
	file   *os.File
	player *mygoaudio.Player
	muted  bool
}

// player plays the stems of a song and keeps the position, in seconds of the
// chart. It belongs to the main thread.
type player struct {
	stems  []*stem
	clicks *clickTrack
	click  *mygoaudio.Player
	// offset is how far the audio runs ahead of the chart.
	offset float64
	// duration is the length of the longest stem, 0 without audio.
	duration float64

	playing bool
	// started tells whether the sound runs: with a negative offset the chart
	// begins before the audio does.
	started       bool
	position      float64
	last          time.Time
	speed, volume float64
}

func newPlayer(folder string, names []string, offset float64) *player {
	p := &player{offset: offset, speed: 1, volume: 0.8, position: 0}
	for _, name := range names {
		path := filepath.Join(folder, name)
		f, err := os.Open(path)
		if err != nil {
			slog.Warn("open stem", "path", path, "error", err)
			continue
		}
		d, err := audio.NewDecoder(f, strings.ToLower(filepath.Ext(name)))
		if err != nil || d.SampleRate() <= 0 {
			slog.Warn("decode stem", "path", path, "error", err)
			f.Close()
			continue
		}
		if n := d.Len(); n > 0 {
			p.duration = max(p.duration, float64(n)/float64(d.SampleRate()))
		}
		s := &stem{name: name, file: f, player: mygoaudio.NewPlayer(safeDecoder{d})}
		s.player.SetPreservesPitch(true).SetVolume(p.volume)
		p.stems = append(p.stems, s)
	}
	// The click track is as long as any chart: an hour.
	p.clicks = &clickTrack{len: 3600 * clickRate}
	p.click = mygoaudio.NewPlayer(p.clicks).SetPreservesPitch(true).SetVolume(0)
	return p
}

func (p *player) players() []*mygoaudio.Player {
	out := []*mygoaudio.Player{p.click}
	for _, s := range p.stems {
		out = append(out, s.player)
	}
	return out
}

// setClicks places the clicks at times of the chart, sorted; none silences
// them.
func (p *player) setClicks(seconds []float64) {
	frames := make([]int64, 0, len(seconds))
	for _, t := range seconds {
		if at := t + p.offset; at >= 0 {
			frames = append(frames, int64(at*clickRate))
		}
	}
	p.clicks.times.Store(&frames)
	if len(frames) == 0 {
		p.click.SetVolume(0)
	} else {
		p.click.SetVolume(1)
	}
}

func (p *player) setVolume(v float64) {
	p.volume = v
	for _, s := range p.stems {
		if !s.muted {
			s.player.SetVolume(v)
		}
	}
}

func (p *player) mute(i int, muted bool) {
	s := p.stems[i]
	s.muted = muted
	if muted {
		s.player.SetVolume(0)
	} else {
		s.player.SetVolume(p.volume)
	}
}

func (p *player) setSpeed(speed float64) {
	p.speed = speed
	for _, m := range p.players() {
		m.SetSpeed(speed)
	}
}

// startSound plays the audio from the current position, if it has begun.
func (p *player) startSound() {
	at := p.position + p.offset
	if at < 0 {
		return
	}
	for _, m := range p.players() {
		m.Seek(time.Duration(at * float64(time.Second)))
	}
	for _, s := range p.stems {
		// A stem that ended would start over.
		if d := s.player.Duration(); d <= 0 || at < d.Seconds() {
			s.player.Play()
		}
	}
	p.click.Play()
	p.started = true
}

func (p *player) stopSound() {
	for _, m := range p.players() {
		m.Pause()
	}
	p.started = false
}

func (p *player) play(now time.Time) {
	p.playing, p.last = true, now
	p.startSound()
}

func (p *player) pause() {
	p.playing = false
	p.stopSound()
}

func (p *player) seek(seconds float64) {
	p.position = max(seconds, 0)
	if p.playing {
		p.stopSound()
		p.startSound()
	}
}

// advance moves the position to now and returns it.
func (p *player) advance(now time.Time) float64 {
	if !p.playing {
		return p.position
	}
	p.position += now.Sub(p.last).Seconds() * p.speed
	p.last = now
	switch {
	case !p.started:
		p.startSound()
	case len(p.stems) > 0:
		// The clock runs smoothly and is pulled toward what is heard.
		master := p.stems[0].player
		for _, s := range p.stems[1:] {
			if s.player.Duration() > master.Duration() {
				master = s.player
			}
		}
		if master.Playing() {
			drift := master.Position().Seconds() - p.offset - p.position
			if math.Abs(drift) > 0.15 {
				p.position += drift
			} else {
				p.position += drift * 0.05
			}
		}
	}
	return p.position
}

func (p *player) close() {
	p.pause()
	p.click.Close()
	for _, s := range p.stems {
		s.player.Close()
		s.file.Close()
	}
	p.stems = nil
}
