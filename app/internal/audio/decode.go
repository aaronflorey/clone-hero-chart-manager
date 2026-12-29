package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"

	mygoaudio "github.com/auron-labs/mygo/audio"
	"github.com/auron-labs/mygo/audio/mp3"
	"github.com/gen2brain/vorbis"
	"github.com/tphakala/go-opus/oggopus"
)

// newDecoder picks a decoder by the content of a file, since .ogg files can
// hold Opus and the other way round. ext helps with MP3 files that start with
// junk.
func newDecoder(r io.ReadSeeker, ext string) (mygoaudio.Decoder, error) {
	head := make([]byte, 64)
	n, err := io.ReadFull(r, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	head = head[:n]
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if bytes.HasPrefix(head, []byte("OggS")) {
		if bytes.Contains(head, []byte("OpusHead")) {
			return newOpusDecoder(r)
		}
		return newVorbisDecoder(r)
	}
	decoder, _, err := mygoaudio.NewDecoder(r)
	if errors.Is(err, mygoaudio.ErrFormat) && ext == ".mp3" {
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		return mp3.NewDecoder(r)
	}
	return decoder, err
}

// vorbisDecoder adapts the Vorbis reader, which can seek and knows its length
// only if what it reads from can seek.
type vorbisDecoder struct{ r *vorbis.Reader }

func newVorbisDecoder(r io.Reader) (mygoaudio.Decoder, error) {
	v, err := vorbis.NewReader(r)
	if err != nil {
		return nil, err
	}
	return vorbisDecoder{v}, nil
}

func (v vorbisDecoder) SampleRate() int { return v.r.Info().SampleRate }
func (v vorbisDecoder) Channels() int   { return v.r.Info().Channels }

func (v vorbisDecoder) Len() int64 {
	if n := v.r.Length(); n > 0 {
		return n
	}
	return -1
}

func (v vorbisDecoder) SetPosition(frame int64) error {
	_, err := v.r.Seek(frame, io.SeekStart)
	return err
}

func (v vorbisDecoder) Read(dst []float32) (int, error) { return v.r.Read(dst) }

// opusDecoder adapts the 16-bit output of the Opus decoder.
type opusDecoder struct {
	d        *oggopus.Decoder
	channels int
	buf      []byte
}

func newOpusDecoder(r io.Reader) (*opusDecoder, error) {
	d, err := oggopus.NewDecoder(r)
	if err != nil {
		return nil, err
	}
	return &opusDecoder{d: d, channels: d.Info().Channels}, nil
}

func (o *opusDecoder) SampleRate() int { return oggopus.OutputSampleRate }
func (o *opusDecoder) Channels() int   { return o.channels }

func (o *opusDecoder) Len() int64 {
	n, err := o.d.Length()
	if err != nil {
		return -1
	}
	return n
}

func (o *opusDecoder) SetPosition(frame int64) error {
	_, err := o.d.SeekToSample(frame)
	return err
}

func (o *opusDecoder) Read(dst []float32) (int, error) {
	size := len(dst) / o.channels * o.channels * 2
	if cap(o.buf) < size {
		o.buf = make([]byte, size)
	}
	n, err := io.ReadFull(o.d, o.buf[:size])
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil // the next read reports the end
	}
	for i := range n / 2 {
		dst[i] = float32(int16(binary.LittleEndian.Uint16(o.buf[2*i:]))) / (1 << 15)
	}
	return n / 2, err
}

// frame is one stereo sample pair.
type frame [2]float32

// speakers says which channel of a surround layout is which.
type speakers struct{ left, right, center, rearLeft, rearRight int }

var (
	// 5.1 as Ogg orders it, and as WAV does. left and right are also the front
	// pair of the other layouts.
	oggSurround = speakers{left: 0, center: 1, right: 2, rearLeft: 3, rearRight: 4}
	wavSurround = speakers{left: 0, right: 1, center: 2, rearLeft: 4, rearRight: 5}
)

// stereoDecoder reads any decoder as stereo, mixing channels as Web Audio does
// into a stereo output: mono goes to both sides, quad and 5.1 are downmixed
// without the LFE, and other layouts keep their front pair.
type stereoDecoder struct {
	mygoaudio.Decoder
	surround speakers
	buf      []float32
	// source is the file being decoded, nil if it cannot fail to be read.
	source *sourceReader
	// usable is set once the file has given sound or been sought into, and
	// ended when damage cut that short.
	usable, ended bool
}

// sourceReader keeps the first failure to read a file, to tell it apart from
// damaged content.
type sourceReader struct {
	io.ReadSeeker
	err error
}

func (s *sourceReader) Read(p []byte) (int, error) {
	n, err := s.ReadSeeker.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && s.err == nil {
		s.err = err
	}
	return n, err
}

func newStereoDecoder(r io.ReadSeeker, ext string) (*stereoDecoder, error) {
	source := &sourceReader{ReadSeeker: r}
	d, err := newDecoder(source, ext)
	if err != nil {
		return nil, err
	}
	if d.Channels() < 1 || d.SampleRate() < 1 || d.SampleRate() > maxSampleRate {
		return nil, errors.New("audio: unsupported channel count or sample rate")
	}
	s := &stereoDecoder{Decoder: d, surround: wavSurround, source: source}
	// The content decides the channel order, not the name of the file.
	switch d.(type) {
	case vorbisDecoder, *opusDecoder:
		s.surround = oggSurround
	}
	return s, nil
}

// SetPosition moves to a frame. Past damage that cannot be crossed there is
// only the end.
func (s *stereoDecoder) SetPosition(frame int64) error {
	s.usable, s.ended = true, false
	err := s.Decoder.SetPosition(frame)
	if err == nil || s.source.err != nil {
		return err
	}
	slog.Warn("seek in damaged audio", "frame", frame, "error", err)
	s.ended = true
	return nil
}

// read fills dst, returning fewer frames only at the end or on an error. A file
// that is cut off or damaged ends where its sound does, as it does in browsers.
func (s *stereoDecoder) read(dst []frame) (frames int, err error) {
	// Damaged files can make a decoder panic, which in a measurement's own
	// goroutine would take the app down.
	defer func() {
		if p := recover(); p != nil {
			frames, err = 0, fmt.Errorf("audio: damaged file: %v", p)
		}
	}()
	if s.ended {
		return 0, nil
	}
	channels := s.Channels()
	if need := len(dst) * channels; cap(s.buf) < need {
		s.buf = make([]float32, need)
	}
	buf := s.buf[:len(dst)*channels]
	var got int
	for got < len(buf) && err == nil {
		var n int
		n, err = s.Read(buf[got:])
		got += n
		if n == 0 && err == nil {
			err = io.ErrNoProgress
		}
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	frames = got / channels
	s.usable = s.usable || frames > 0
	switch {
	case s.source != nil && s.source.err != nil:
		err = s.source.err
	case err != nil && s.usable:
		slog.Warn("audio is damaged, using what decodes", "error", err)
		s.ended, err = true, nil
	}
	const half = 0.7071067811865476 // -3 dB
	for i := range frames {
		in := buf[i*channels:][:channels]
		switch channels {
		case 1:
			dst[i] = frame{in[0], in[0]}
		case 4:
			dst[i] = frame{0.5 * (in[0] + in[2]), 0.5 * (in[1] + in[3])}
		case 6:
			sp := s.surround
			dst[i] = frame{
				in[sp.left] + half*(in[sp.center]+in[sp.rearLeft]),
				in[sp.right] + half*(in[sp.center]+in[sp.rearRight]),
			}
		case 3, 5, 7, 8:
			// Ogg puts the center between the front left and right.
			dst[i] = frame{in[s.surround.left], in[s.surround.right]}
		default:
			dst[i] = frame{in[0], in[1]}
		}
	}
	return frames, err
}
