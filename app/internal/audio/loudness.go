package audio

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"

	"golang.org/x/sync/errgroup"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// Loudness is measured at this rate, which the filter coefficients are for.
const measureRate = 48000

// blockFrames is how much is decoded at a time.
const blockFrames = measureRate / 2

// Loudness measures the integrated loudness (EBU R128 / ITU-R BS.1770) of the
// mix a song plays and its sample peak. LUFS is -Inf for silence. The loudness
// is that of the mono downmix, so that mono and stereo songs compare; the peak
// is that of the stereo mix. One measurement runs at a time.
func (s *Service) Loudness(ctx context.Context, rel string) (model.Loudness, error) {
	select {
	case s.measuring <- struct{}{}:
	case <-ctx.Done():
		return model.Loudness{}, ctx.Err()
	}
	defer func() { <-s.measuring }()

	folder, names, _, err := s.songFiles(rel)
	if err != nil {
		return model.Loudness{}, fmt.Errorf("measure loudness of %q: %w", rel, err)
	}
	if len(names) == 0 {
		return model.Loudness{}, fmt.Errorf("measure loudness of %q: %w", rel, errors.New("no audio files"))
	}

	// Stems of the same rate are summed before resampling, which gives the same
	// signal for less work.
	byRate := map[int]*stemMix{}
	var mix mixdown
	for _, name := range names {
		path := filepath.Join(folder, name)
		file, err := s.openFile(path, nil)
		if err != nil {
			return model.Loudness{}, fmt.Errorf("measure loudness: %w", err)
		}
		defer file.Close()
		decoder, err := newStereoDecoder(file, extension(name))
		if err != nil {
			return model.Loudness{}, fmt.Errorf("measure loudness: decode %q: %w", path, err)
		}
		rate := decoder.SampleRate()
		group := byRate[rate]
		if group == nil {
			group = &stemMix{ctx: ctx}
			byRate[rate] = group
			if rate == measureRate {
				mix = append(mix, group)
			} else {
				mix = append(mix, newResampler(group, rate, measureRate))
			}
		}
		group.stems = append(group.stems, decoder)
	}

	loudness, err := measure(ctx, mix)
	if err != nil {
		return model.Loudness{}, fmt.Errorf("measure loudness of %q: %w", rel, ctxErr(ctx, err))
	}
	return loudness, nil
}

// stemMix sums stems of one sample rate, decoding them in parallel.
type stemMix struct {
	ctx   context.Context
	stems []*stereoDecoder
	bufs  [][]frame
}

func (m *stemMix) read(dst []frame) (int, error) {
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	if m.bufs == nil {
		m.bufs = make([][]frame, len(m.stems))
	}
	lengths := make([]int, len(m.stems))
	var decoding errgroup.Group
	decoding.SetLimit(runtime.GOMAXPROCS(0))
	for i, stem := range m.stems {
		if cap(m.bufs[i]) < len(dst) {
			m.bufs[i] = make([]frame, len(dst))
		}
		decoding.Go(func() error {
			n, err := stem.read(m.bufs[i][:len(dst)])
			lengths[i] = n
			return err
		})
	}
	if err := decoding.Wait(); err != nil {
		return 0, err
	}
	clear(dst)
	var longest int
	for i, n := range lengths {
		longest = max(longest, n)
		for j, in := range m.bufs[i][:n] {
			dst[j][0] += in[0]
			dst[j][1] += in[1]
		}
	}
	return longest, nil
}

// mixdown sums the groups of different rates.
type mixdown []frameReader

func (m mixdown) read(dst []frame) (int, error) {
	longest, err := m[0].read(dst)
	if err != nil || len(m) == 1 {
		return longest, err
	}
	clear(dst[longest:])
	buf := make([]frame, len(dst))
	for _, src := range m[1:] {
		n, err := src.read(buf)
		if err != nil {
			return 0, err
		}
		longest = max(longest, n)
		for i, in := range buf[:n] {
			dst[i][0] += in[0]
			dst[i][1] += in[1]
		}
	}
	return longest, nil
}

// biquad is one Direct Form I filter stage.
type biquad struct {
	b0, b1, b2, a1, a2 float64
	x1, x2, y1, y2     float64
}

func (f *biquad) next(x float32) float32 {
	xn := float64(x)
	yn := f.b0*xn + f.b1*f.x1 + f.b2*f.x2 - f.a1*f.y1 - f.a2*f.y2
	f.x2, f.x1 = f.x1, xn
	f.y2, f.y1 = f.y1, yn
	return float32(yn)
}

// measure reads a 48 kHz stereo mix to its end.
func measure(ctx context.Context, mix frameReader) (model.Loudness, error) {
	// K-weighting (BS.1770-4).
	shelf := biquad{b0: 1.53512485958697, b1: -2.69169618940638, b2: 1.19839281085285, a1: -1.69065929318241, a2: 0.73248077421585}
	highpass := biquad{b0: 1, b1: -2, b2: 1, a1: -1.99004745483398, a2: 0.99007225036621}

	// Energy is summed over 100 ms segments; a gating block is four of them.
	const segmentFrames = measureRate / 10
	var segments []float64
	var energy float64
	var filled int
	var peak float32
	block := make([]frame, blockFrames)
	for {
		if err := ctx.Err(); err != nil {
			return model.Loudness{}, err
		}
		n, err := mix.read(block)
		if err != nil {
			return model.Loudness{}, err
		}
		for _, in := range block[:n] {
			peak = max(peak, max(in[0], -in[0]), max(in[1], -in[1]))
			mono := float32(0.5 * (float64(in[0]) + float64(in[1])))
			v := float64(highpass.next(shelf.next(mono)))
			energy += v * v
			if filled++; filled == segmentFrames {
				segments = append(segments, energy)
				energy, filled = 0, 0
			}
		}
		if n < len(block) {
			return model.Loudness{LUFS: gatedLoudness(segments), Peak: float64(peak)}, nil
		}
	}
}

// gatedLoudness applies the BS.1770 gates to 400 ms blocks with 75 % overlap:
// an absolute one at -70 LKFS and a relative one 10 LU under what passes it.
func gatedLoudness(segments []float64) float64 {
	const absoluteGate = -70
	loudness := func(z float64) float64 { return -0.691 + 10*math.Log10(z) }
	var blocks []float64
	for i := 0; i+3 < len(segments); i++ {
		blocks = append(blocks, (segments[i]+segments[i+1]+segments[i+2]+segments[i+3])/(0.4*measureRate))
	}
	mean := func(gate float64) (float64, bool) {
		var sum float64
		var count int
		for _, z := range blocks {
			if z > 0 && loudness(z) >= gate {
				sum += z
				count++
			}
		}
		return sum / float64(count), count > 0
	}
	ungated, ok := mean(absoluteGate)
	if !ok {
		return math.Inf(-1)
	}
	gated, ok := mean(max(absoluteGate, loudness(ungated)-10))
	if !ok {
		return math.Inf(-1)
	}
	return loudness(gated)
}
