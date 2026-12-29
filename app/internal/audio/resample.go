package audio

import "math"

// maxSampleRate bounds the size of the resampling filter.
const maxSampleRate = 384000

// frameReader yields stereo frames. read fills dst, returning fewer frames only
// at the end.
type frameReader interface {
	read(dst []frame) (int, error)
}

// resampler converts a frameReader to another rate with a polyphase
// Kaiser-windowed sinc filter.
type resampler struct {
	src frameReader
	// Output frame i lies at input position i*down/up.
	up, down int
	// half is the filter's reach in input frames; taps has 2*half
	// coefficients for each of the up phases.
	half int
	taps []float32
	// buf holds input frames, the first of them at input position start.
	buf    []frame
	start  int
	next   int // next output frame
	total  int // input frames read
	srcEnd bool
}

func newResampler(src frameReader, from, to int) *resampler {
	a, b := from, to
	for b != 0 {
		a, b = b, a%b
	}
	up, down := to/a, from/a
	cutoff := 0.95 * min(1, float64(up)/float64(down))
	half := int(math.Ceil(32 / cutoff))
	const beta = 9.0
	taps := make([]float32, up*2*half)
	for phase := range up {
		row := taps[phase*2*half:][:2*half]
		var sum float64
		values := make([]float64, len(row))
		for k := range values {
			x := float64(k-half+1) - float64(phase)/float64(up)
			w := x / float64(half)
			v := bessel0(beta * math.Sqrt(max(0, 1-w*w)))
			if x != 0 {
				v *= math.Sin(math.Pi*cutoff*x) / (math.Pi * cutoff * x)
			}
			values[k], sum = v, sum+v
		}
		for k, v := range values {
			row[k] = float32(v / sum) // unit gain at DC
		}
	}
	// Silence before the start fills the first filter window.
	return &resampler{src: src, up: up, down: down, half: half, taps: taps, buf: make([]frame, half-1), start: 1 - half}
}

// bessel0 is the modified Bessel function of the first kind of order zero.
func bessel0(x float64) float64 {
	sum, term := 1.0, 1.0
	for k := 1; term > 1e-12*sum; k++ {
		h := x / 2 / float64(k)
		term *= h * h
		sum += term
	}
	return sum
}

func (r *resampler) read(dst []frame) (int, error) {
	for n := range dst {
		position := int(int64(r.next) * int64(r.down) / int64(r.up))
		phase := int(int64(r.next) * int64(r.down) % int64(r.up))
		first := position - r.half + 1
		for !r.srcEnd && first+2*r.half > r.start+len(r.buf) {
			if err := r.fill(first); err != nil {
				return n, err
			}
		}
		if r.srcEnd && position >= r.total {
			return n, nil
		}
		// Past the end the window reads silence.
		window := r.buf[first-r.start:]
		window = window[:min(len(window), 2*r.half)]
		taps := r.taps[phase*2*r.half:]
		var left, right float32
		for k, in := range window {
			left += taps[k] * in[0]
			right += taps[k] * in[1]
		}
		dst[n] = frame{left, right}
		r.next++
	}
	return len(dst), nil
}

// fill drops input before keep and reads more.
func (r *resampler) fill(keep int) error {
	r.buf = r.buf[:copy(r.buf, r.buf[keep-r.start:])]
	r.start = keep
	const block = 8192
	held := len(r.buf)
	r.buf = append(r.buf, make([]frame, block)...)
	n, err := r.src.read(r.buf[held:])
	r.buf = r.buf[:held+n]
	r.total += n
	r.srcEnd = n < block
	return err
}
