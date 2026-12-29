package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"

	mygoaudio "github.com/auron-labs/mygo/audio"
)

const wavHeaderSize = 44

// wavHeader describes 16-bit PCM data of the given size.
func wavHeader(rate, channels int, size int64) []byte {
	h := make([]byte, wavHeaderSize)
	le := binary.LittleEndian
	copy(h, "RIFF")
	le.PutUint32(h[4:], uint32(wavHeaderSize-8+size))
	copy(h[8:], "WAVEfmt ")
	le.PutUint32(h[16:], 16)
	le.PutUint16(h[20:], 1) // PCM
	le.PutUint16(h[22:], uint16(channels))
	le.PutUint32(h[24:], uint32(rate))
	le.PutUint32(h[28:], uint32(rate*channels*2))
	le.PutUint16(h[32:], uint16(channels*2))
	le.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	le.PutUint32(h[40:], uint32(size))
	return h
}

func pcm16(v float32) uint16 {
	return uint16(int16(max(-32768, min(32767, math.Round(float64(v)*32768)))))
}

// wavReader is a WAV rendering of a decoder, decoded as it is read. Its size is
// known up front from the decoder's length: audio that ends early is padded
// with silence, so that the size stays true.
type wavReader struct {
	source   *stereoDecoder
	header   []byte
	channels int
	size     int64 // of the whole file
	offset   int64 // next byte to read
	decoded  int64 // frame the decoder is at
	buf      []frame
	pending  []byte // encoded bytes from offset on
}

func newWAVReader(file io.ReadSeeker) (*wavReader, error) {
	source, err := newStereoDecoder(file, ".ogg")
	if err != nil {
		return nil, err
	}
	channels := min(source.Channels(), 2)
	frames := source.Len()
	if frames < 0 || frames > (math.MaxUint32-wavHeaderSize)/int64(channels*2) {
		return nil, fmt.Errorf("audio: no usable length (%d frames)", frames)
	}
	data := frames * int64(channels) * 2
	return &wavReader{
		source:   source,
		header:   wavHeader(source.SampleRate(), channels, data),
		channels: channels,
		size:     wavHeaderSize + data,
		buf:      make([]frame, 4096),
	}, nil
}

func (w *wavReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += w.offset
	case io.SeekEnd:
		offset += w.size
	}
	if offset < 0 {
		return 0, errors.New("audio: seek before start")
	}
	if offset != w.offset {
		w.offset, w.pending = offset, nil
	}
	return offset, nil
}

func (w *wavReader) Read(p []byte) (int, error) {
	if w.offset >= w.size {
		return 0, io.EOF
	}
	if w.offset < wavHeaderSize {
		n := copy(p, w.header[w.offset:])
		w.offset += int64(n)
		return n, nil
	}
	if len(w.pending) == 0 {
		if err := w.decode(); err != nil {
			// The response is already under way, so this is the only report.
			if !errors.Is(err, os.ErrClosed) {
				slog.Warn("convert audio to WAV", "offset", w.offset, "error", err)
			}
			return 0, err
		}
	}
	n := copy(p, w.pending)
	w.pending = w.pending[n:]
	w.offset += int64(n)
	return n, nil
}

// decode fills pending with the bytes at offset.
func (w *wavReader) decode() error {
	frameSize := int64(w.channels * 2)
	at := (w.offset - wavHeaderSize) / frameSize
	if at != w.decoded {
		if err := w.source.SetPosition(at); err != nil {
			return fmt.Errorf("audio: seek to frame %d: %w", at, err)
		}
		w.decoded = at
	}
	want := int(min(int64(len(w.buf)), (w.size-wavHeaderSize)/frameSize-at))
	n, err := w.source.read(w.buf[:want])
	if err != nil {
		return err
	}
	clear(w.buf[n:want])
	w.decoded += int64(want)
	w.pending = appendPCM(nil, w.buf[:want], w.channels)[(w.offset-wavHeaderSize)%frameSize:]
	return nil
}

func appendPCM(dst []byte, frames []frame, channels int) []byte {
	for _, f := range frames {
		for c := range channels {
			dst = binary.LittleEndian.AppendUint16(dst, pcm16(f[c]))
		}
	}
	return dst
}

// OggToWAV converts Ogg Vorbis or Opus bytes to a 16-bit WAV file, for web
// views that cannot play Ogg. The data may be cut off mid page or have pages
// missing after the headers, as a preview taken from part of a file does.
func OggToWAV(data []byte) ([]byte, error) {
	// The reader is not seekable to the decoders, which would otherwise look
	// for a length the data does not have.
	stream := struct{ io.Reader }{bytes.NewReader(data)}
	var decoder mygoaudio.Decoder
	var err error
	if bytes.Contains(data[:min(len(data), 64)], []byte("OpusHead")) {
		decoder, err = newOpusDecoder(stream)
	} else {
		decoder, err = newVorbisDecoder(stream)
	}
	if err != nil {
		return nil, fmt.Errorf("audio: read Ogg headers: %w", err)
	}
	channels := decoder.Channels()
	source := &stereoDecoder{Decoder: decoder, surround: oggSurround}
	out := min(channels, 2)
	wav := make([]byte, wavHeaderSize)
	buf := make([]frame, 4096)
	for {
		n, err := source.read(buf)
		wav = appendPCM(wav, buf[:n], out)
		// The cut off end of the data is not an error once there is sound.
		if err != nil && len(wav) == wavHeaderSize {
			return nil, fmt.Errorf("audio: decode Ogg: %w", err)
		}
		if err != nil || n < len(buf) {
			break
		}
	}
	if len(wav) == wavHeaderSize {
		return nil, errors.New("audio: no sound in Ogg data")
	}
	copy(wav, wavHeader(decoder.SampleRate(), out, int64(len(wav)-wavHeaderSize)))
	return wav, nil
}
