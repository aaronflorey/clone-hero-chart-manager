package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/audio"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
)

type memoryCache map[string]struct {
	loudness  model.Loudness
	signature string
}

func (c memoryCache) Loudness(rel string) (model.Loudness, string, bool, error) {
	row, ok := c[rel]
	return row.loudness, row.signature, ok, nil
}

func (c memoryCache) SetLoudness(rel string, l model.Loudness, signature string) error {
	c[rel] = struct {
		loudness  model.Loudness
		signature string
	}{l, signature}
	return nil
}

func newService(t *testing.T, oggAsWAV bool) (*audio.Service, string, memoryCache) {
	t.Helper()
	songs := t.TempDir()
	store := config.New(t.TempDir(), nil)
	if _, err := store.Update(func(c *model.AppConfig) { c.SongsDir = songs }); err != nil {
		t.Fatal(err)
	}
	cache := memoryCache{}
	s, err := audio.New(audio.Options{Config: store, Roots: roots.New(store), Cache: cache, OggAsWAV: oggAsWAV})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, songs, cache
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func get(t *testing.T, url string, header ...string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		if header[i] == "Host" {
			req.Host = header[i+1]
		} else {
			req.Header.Set(header[i], header[i+1])
		}
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, body
}

func TestServerServesOnlyLibraryAudio(t *testing.T) {
	s, songs, _ := newService(t, false)
	song := filepath.Join(songs, "A # 100%", "song.mp3")
	write(t, song, []byte("0123456789"))
	write(t, filepath.Join(songs, "song.ini"), []byte("[song]"))
	outside := filepath.Join(t.TempDir(), "song.mp3")
	write(t, outside, []byte("secret"))

	res, body := get(t, s.URL(song), "Range", "bytes=2-4")
	if res.StatusCode != http.StatusPartialContent || string(body) != "234" ||
		res.Header.Get("Content-Type") != "audio/mpeg" || res.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("range: %d %q %v", res.StatusCode, body, res.Header)
	}

	u, err := url.Parse(s.URL(song))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Split(u.EscapedPath(), "/")[1]
	for name, test := range map[string]struct {
		url    string
		header []string
		status int
	}{
		"outside the library": {s.URL(outside), nil, http.StatusForbidden},
		"escaping with dots":  {s.URL(songs + "/../" + filepath.Base(filepath.Dir(outside)) + "/song.mp3"), nil, http.StatusForbidden},
		"not audio":           {s.URL(filepath.Join(songs, "song.ini")), nil, http.StatusForbidden},
		"wrong token":         {strings.Replace(s.URL(song), token, "guess", 1), nil, http.StatusForbidden},
		"foreign host":        {s.URL(song), []string{"Host", "evil.example"}, http.StatusForbidden},
		"missing":             {s.URL(filepath.Join(songs, "none.ogg")), nil, http.StatusNotFound},
	} {
		if res, body := get(t, test.url, test.header...); res.StatusCode != test.status || len(body) != 0 {
			t.Errorf("%s: %d %q", name, res.StatusCode, body)
		}
	}
}

func TestCloseUnderAbortsStalledDownload(t *testing.T) {
	s, songs, _ := newService(t, false)
	song := filepath.Join(songs, "Song", "song.wav")
	// Larger than the socket buffers, so the server blocks on the idle client.
	const size = 16 << 20
	write(t, song, make([]byte, size))
	res, err := http.Get(s.URL(song))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if _, err := io.ReadFull(res.Body, make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}

	s.CloseUnder(filepath.Join(songs, "Song"))
	done := make(chan int64)
	go func() {
		n, _ := io.Copy(io.Discard, res.Body)
		done <- n
	}()
	select {
	case n := <-done:
		if n >= size-1024 {
			t.Errorf("the whole file was still served")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the response was not aborted")
	}
}

func TestSongAudioPicksTheMix(t *testing.T) {
	s, songs, _ := newService(t, false)
	for _, name := range []string{"song.ogg", "Guitar.ogg", "drums_1.opus", "Crowd.ogg", "album.png"} {
		write(t, filepath.Join(songs, "Stems", name), nil)
	}
	write(t, filepath.Join(songs, "Stems", "song.ini"), []byte("\ufeff[song]\r\n  Preview_Start_Time = 41000\r\n"))
	write(t, filepath.Join(songs, "Clip", "song.ogg"), nil)
	write(t, filepath.Join(songs, "Clip", "Preview.ogg"), nil)
	write(t, filepath.Join(songs, "Clip", "song.ini"), []byte("preview_start_time=5"))
	write(t, filepath.Join(songs, "Unset", "song.ogg"), nil)
	write(t, filepath.Join(songs, "Unset", "song.ini"), []byte("preview_start_time = -1"))

	for rel, want := range map[string]struct {
		tracks string
		start  int
	}{
		"Stems": {"Guitar.ogg drums_1.opus song.ogg", 41000},
		"Clip":  {"Preview.ogg", 0},
		"Unset": {"song.ogg", 0},
		"..":    {"", 0},
		"Gone":  {"", 0},
	} {
		got := s.SongAudio(rel)
		var names []string
		for _, track := range got.Tracks {
			names = append(names, track.Name)
		}
		start := 0
		if got.PreviewStartMs != nil {
			start = *got.PreviewStartMs
		}
		if strings.Join(names, " ") != want.tracks || start != want.start {
			t.Errorf("%s: tracks %q start %d", rel, names, start)
		}
	}
}

func TestLoudnessCacheFollowsFileSignature(t *testing.T) {
	s, songs, cache := newService(t, false)
	for name, data := range map[string]string{"song.ogg": "abc", "bass.ogg": "de"} {
		path := filepath.Join(songs, "Song", name)
		write(t, path, []byte(data))
		modified := time.Unix(1700000000, 123_500_000)
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	want := model.Loudness{LUFS: -12.5, Peak: 0.9}
	if err := s.StoreLoudness("Song", want); err != nil {
		t.Fatal(err)
	}
	if got := cache["Song"].signature; got != "bass.ogg:2:1700000000124|song.ogg:3:1700000000124" {
		t.Errorf("signature %q", got)
	}
	if got, err := s.CachedLoudness("Song"); err != nil || got == nil || *got != want {
		t.Errorf("cached %v %v", got, err)
	}
	write(t, filepath.Join(songs, "Song", "song.ogg"), []byte("changed"))
	if got, err := s.CachedLoudness("Song"); err != nil || got != nil {
		t.Errorf("after change %v %v", got, err)
	}
}

func TestOggAsWAV(t *testing.T) {
	s, songs, _ := newService(t, true)
	for name, channels := range map[string]int{"tone.ogg": 2, "tone.opus": 1} {
		path := filepath.Join(songs, name)
		write(t, path, fixture(t, name))
		res, full := get(t, s.URL(path))
		want := 44 + 3*48000*channels*2
		if res.Header.Get("Content-Type") != "audio/wav" || res.ContentLength != int64(want) || len(full) != want {
			t.Fatalf("%s: %v, length %d and %d, want %d", name, res.Header, res.ContentLength, len(full), want)
		}
		// Seeking into the middle must give the same sound, give or take the
		// decoder's state after a seek.
		from := want/2 + 1
		_, part := get(t, s.URL(path), "Range", "bytes="+strconv.Itoa(from)+"-")
		if len(part) != want-from {
			t.Fatalf("%s: range length %d", name, len(part))
		}
		for i := 1; i+1 < len(part); i += 2 {
			a := int16(binary.LittleEndian.Uint16(part[i:]))
			b := int16(binary.LittleEndian.Uint16(full[from+i:]))
			if d := int(a) - int(b); d < -64 || d > 64 {
				t.Fatalf("%s: byte %d differs: %d and %d", name, from+i, a, b)
			}
		}
	}
}

func TestOggToWAVTakesCutData(t *testing.T) {
	for name, channels := range map[string]int{"tone.ogg": 2, "tone.opus": 1} {
		data := fixture(t, name)
		wav, err := audio.OggToWAV(data[:len(data)*3/4])
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		seconds := float64(len(wav)-44) / float64(48000*channels*2)
		if seconds < 1 || seconds >= 3 || int(binary.LittleEndian.Uint32(wav[40:])) != len(wav)-44 {
			t.Errorf("%s: %.2f s", name, seconds)
		}
	}
	if _, err := audio.OggToWAV([]byte("OggS nonsense")); err == nil {
		t.Error("garbage was accepted")
	}
}

// sine is a 16-bit WAV of a 997 Hz tone, or of silence.
func sine(rate, channels int, amplitude float64) []byte {
	frames := 2 * rate
	data := make([]byte, 0, frames*channels*2)
	for i := range frames {
		v := int16(math.Round(amplitude * 32768 * math.Sin(2*math.Pi*997*float64(i)/float64(rate))))
		for range channels {
			data = binary.LittleEndian.AppendUint16(data, uint16(v))
		}
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(channels), uint32(rate), uint32(rate * channels * 2), uint16(channels * 2), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

func TestLoudness(t *testing.T) {
	s, songs, _ := newService(t, false)
	amplitude := math.Pow(10, -23.0/20)
	write(t, filepath.Join(songs, "Mono", "song.wav"), sine(48000, 1, amplitude))
	// Two stems of different rates add up to twice the amplitude.
	write(t, filepath.Join(songs, "Stems", "song.wav"), sine(48000, 2, amplitude))
	write(t, filepath.Join(songs, "Stems", "guitar.wav"), sine(44100, 1, amplitude))
	write(t, filepath.Join(songs, "Stems", "crowd.wav"), sine(48000, 2, 0.9))
	write(t, filepath.Join(songs, "Silent", "song.wav"), sine(48000, 2, 0))

	for rel, want := range map[string]struct{ lufs, peak float64 }{
		"Mono":  {-26.01, amplitude},
		"Stems": {-19.99, 2 * amplitude},
	} {
		got, err := s.Loudness(context.Background(), rel)
		if err != nil || math.Abs(got.LUFS-want.lufs) > 0.05 || math.Abs(got.Peak-want.peak) > 0.002 {
			t.Errorf("%s: %+v %v, want %+v", rel, got, err, want)
		}
	}

	silent, err := s.Loudness(context.Background(), "Silent")
	if err != nil || !math.IsInf(silent.LUFS, -1) || silent.Peak != 0 {
		t.Errorf("silence: %+v %v", silent, err)
	}
	if encoded, err := json.Marshal(silent); err != nil || string(encoded) != `{"lufs":null,"peak":0}` {
		t.Errorf("silence as JSON: %s %v", encoded, err)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Loudness(cancelled, "Mono"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// Damaged downloads still play in browsers, so they must still play and measure.
func TestDamagedOggAndMP3(t *testing.T) {
	s, songs, _ := newService(t, true)
	tone := fixture(t, "tone.ogg")
	junk := append(bytes.Clone(tone), bytes.Repeat([]byte{0x5a}, 4000)...)
	for name, data := range map[string][]byte{"cut.ogg": tone[:len(tone)*3/4], "junk.ogg": junk} {
		path := filepath.Join(songs, name, name)
		write(t, path, data)
		res, full := get(t, s.URL(path))
		if int64(len(full)) != res.ContentLength || len(full) < 44+48000*4 {
			t.Fatalf("%s: got %d of %d bytes", name, len(full), res.ContentLength)
		}
		// A player may jump straight to the end, past the last sound.
		_, tail := get(t, s.URL(path), "Range", "bytes="+strconv.Itoa(len(full)-1000)+"-")
		if len(tail) != 1000 {
			t.Errorf("%s: tail of %d bytes", name, len(tail))
		}
		if got, err := s.Loudness(context.Background(), name); err != nil || got.Peak == 0 {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

func TestOggUnderAnotherNameIsConverted(t *testing.T) {
	s, songs, _ := newService(t, true)
	for _, name := range []string{"song.mp3", "guitar.wav"} {
		path := filepath.Join(songs, name)
		write(t, path, fixture(t, "tone.ogg"))
		res, body := get(t, s.URL(path))
		if res.Header.Get("Content-Type") != "audio/wav" || !bytes.HasPrefix(body, []byte("RIFF")) {
			t.Errorf("%s: %q starting %q", name, res.Header.Get("Content-Type"), body[:min(len(body), 4)])
		}
	}
}

// A measurement whose files are taken away must fail, not report what it had.
func TestCloseUnderFailsMeasurement(t *testing.T) {
	s, songs, _ := newService(t, false)
	song := filepath.Join(songs, "Long")
	// Long enough that the measurement is still reading when the files close.
	data := sine(48000, 2, 0.1)
	data = append(data[:44], bytes.Repeat(data[44:], 100)...)
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	binary.LittleEndian.PutUint32(data[40:], uint32(len(data)-44))
	write(t, filepath.Join(song, "song.wav"), data)
	done := make(chan error)
	go func() {
		_, err := s.Loudness(context.Background(), "Long")
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	s.CloseUnder(song)
	if err := <-done; !errors.Is(err, os.ErrClosed) {
		t.Errorf("got %v", err)
	}
}

// Surround stems play and measure as their stereo downmix. The fixtures are
// 0.8 s with one tone per channel, so the expected sound follows from the tones.
// Loudness and peak are those of ffmpeg's decode of the same downmix.
func TestSurroundVorbis(t *testing.T) {
	const rate, frames, half = 48000, 38400, math.Sqrt2 / 2
	s, songs, _ := newService(t, true)
	for name, want := range map[string]struct {
		lufs, peak  float64
		left, right func(tone func(amplitude, hz float64) float64) float64
	}{
		// FL, FR, FC, LFE, BL, BR: the LFE is left out.
		"surround51.ogg": {
			-17.0, 0.4066,
			func(tone func(a, hz float64) float64) float64 {
				return tone(0.3, 400) + half*(tone(0.15, 800)+tone(0.1, 1000))
			},
			func(tone func(a, hz float64) float64) float64 {
				return tone(0.2, 600) + half*(tone(0.15, 800)+tone(0.05, 1200))
			},
		},
		// FL, FR, FC: only the front pair is heard.
		"surround30.ogg": {
			-18.5, 0.3087,
			func(tone func(a, hz float64) float64) float64 { return tone(0.3, 400) },
			func(tone func(a, hz float64) float64) float64 { return tone(0.2, 600) },
		},
	} {
		data := fixture(t, name)
		path := filepath.Join(songs, name, "song.ogg")
		write(t, path, data)

		got, err := s.Loudness(context.Background(), name)
		if err != nil || math.Abs(got.LUFS-want.lufs) > 0.1 || math.Abs(got.Peak-want.peak) > 0.005 {
			t.Errorf("%s: %+v %v, want %v LUFS, peak %v", name, got, err, want.lufs, want.peak)
		}

		_, served := get(t, s.URL(path))
		converted, err := audio.OggToWAV(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for way, wav := range map[string][]byte{"served": served, "converted": converted} {
			if len(wav) != 44+frames*4 {
				t.Errorf("%s %s: %d bytes", name, way, len(wav))
				continue
			}
			// The lossy coding is least exact at the two ends.
			for i := 1000; i < frames-1000; i++ {
				tone := func(amplitude, hz float64) float64 {
					return amplitude * math.Sin(2*math.Pi*hz*float64(i)/rate)
				}
				left := float64(int16(binary.LittleEndian.Uint16(wav[44+4*i:]))) / 32768
				right := float64(int16(binary.LittleEndian.Uint16(wav[46+4*i:]))) / 32768
				if math.Abs(left-want.left(tone)) > 0.02 || math.Abs(right-want.right(tone)) > 0.02 {
					t.Errorf("%s %s: frame %d is %.3f, %.3f, want %.3f, %.3f",
						name, way, i, left, right, want.left(tone), want.right(tone))
					break
				}
			}
		}
	}
}
