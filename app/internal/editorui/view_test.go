package editorui

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/auron-labs/mygo/ui"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chart"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/editor"
)

type fakeShell struct {
	errors []error
	title  string
	answer bool
}

func (f *fakeShell) pick(bool, func(string))                 {}
func (f *fakeShell) confirm(_, _, _ string, done func(bool)) { done(f.answer) }
func (f *fakeShell) report(_ string, err error)              { f.errors = append(f.errors, err) }
func (f *fakeShell) setTitle(title string)                   { f.title = title }
func (f *fakeShell) close()                                  {}

// silence is a WAV file of some seconds.
func silence(seconds int) []byte {
	const rate = 8000
	data := make([]byte, seconds*rate*2)
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

func songFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("song.wav", silence(20))
	write("song.ini", []byte("[song]\r\nname = Test Song\r\nartist = Someone\r\n"))
	return dir
}

func openView(t *testing.T, path string) (*view, *ui.Tester, *fakeShell) {
	t.Helper()
	shell := &fakeShell{}
	v := newView(shell)
	tt := ui.NewTester(v.build, 1400, 820)
	t.Cleanup(tt.Close)
	v.open(path)
	tt.Frame()
	tt.Frame()
	if len(shell.errors) > 0 {
		t.Fatal(shell.errors)
	}
	return v, tt, shell
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
}

func TestCreateEditSave(t *testing.T) {
	dir := songFolder(t)
	v, tt, shell := openView(t, dir)
	if shell.title != "• Someone - Test Song - Chart Editor" {
		t.Error("title", shell.title)
	}

	// Click an empty spot of the grid: a note on that lane and line.
	box, ok := tt.Find("Note grid")
	if !ok {
		t.Fatal("no grid", tt.Texts())
	}
	row := (box.H - header) / 6
	playhead := box.X + gutter + (box.W-gutter)*0.2
	tt.ClickAt(ui.Point{X: playhead, Y: box.Y + header + row*1.5})
	want := []chart.Note{{Tick: 0, Lane: 1}}
	if got := v.doc.ed.Notes(); !slices.Equal(got, want) {
		t.Fatalf("after a click: %+v", got)
	}

	// Number keys place notes at the cursor, which the arrows move.
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.Key3)
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.Key1)
	if got := v.doc.ed.Notes(); len(got) != 3 || got[1] != (chart.Note{Tick: 48, Lane: 2}) {
		t.Fatalf("after keys: %+v", got)
	}

	// Dragging a note moves it down a lane.
	from := ui.Point{X: playhead - float32(v.doc.ed.Timing().Seconds(96)*220), Y: box.Y + header + row*1.5}
	from.X = v.gridX(box, 0)
	tt.Drag(from, ui.Point{X: from.X, Y: from.Y + row})
	if _, found := v.doc.ed.Find(editor.Key{Tick: 0, Lane: 2}); !found {
		t.Fatalf("after a drag: %+v", v.doc.ed.Notes())
	}

	tt.Key(ui.Cmd, ui.KeyZ)
	if _, found := v.doc.ed.Find(editor.Key{Tick: 0, Lane: 1}); !found {
		t.Fatalf("after undo: %+v", v.doc.ed.Notes())
	}

	tt.Key(ui.Cmd, ui.KeyA)
	click(t, tt, "Star power")
	click(t, tt, "HOPO")
	click(t, tt, "Save")
	if len(shell.errors) > 0 || v.modified() {
		t.Fatal("not saved", shell.errors)
	}
	s, err := chart.Load(filepath.Join(dir, "notes.chart"))
	if err != nil {
		t.Fatal(err)
	}
	track := s.Tracks[chart.TrackID{Instrument: chart.Guitar, Difficulty: chart.Expert}]
	if len(track.Notes) != 3 || len(track.StarPower) != 1 {
		t.Errorf("saved: %+v", track)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("signals written while making the view: %v", w)
	}
}

// gridX is where a tick shows on the grid.
func (v *view) gridX(box ui.Rect, tick int64) float32 {
	d := v.doc
	return box.X + gutter + (box.W-gutter)*0.2 + float32((d.ed.Timing().Seconds(float64(tick))-d.pos.Peek())*d.zoom.Peek())
}

func TestSaveKeepsOriginalAndNoticesChanges(t *testing.T) {
	dir := songFolder(t)
	path := filepath.Join(dir, "notes.chart")
	original := []byte("[Song]\n{\n  Resolution = 192\n}\n[SyncTrack]\n{\n  0 = B 120000\n}\n[ExpertSingle]\n{\n  0 = N 0 0\n}\n")
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	v, _, shell := openView(t, dir)
	v.doc.ed.Add(chart.Note{Tick: 192, Lane: 1})
	// Someone else writes the file: saving asks, and "no" leaves it.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	v.save(false, nil)
	if got, _ := os.ReadFile(path); !bytes.Equal(got, original) {
		t.Fatal("overwrote a changed file without asking")
	}
	shell.answer = true
	v.save(false, nil)
	v.save(false, nil)
	if got, _ := os.ReadFile(path + chart.BackupSuffix); !bytes.Equal(got, original) {
		t.Errorf("backup: %q", got)
	}
	if got, _ := os.ReadFile(path); bytes.Equal(got, original) {
		t.Error("not saved")
	}
}

func TestInstrumentsAndPlayback(t *testing.T) {
	v, tt, _ := openView(t, songFolder(t))
	v.doc.ed.Add(chart.Note{Tick: 384, Lane: 0})
	for _, id := range []chart.Instrument{chart.Drums, chart.GHLGuitar, chart.Vocals, chart.Guitar} {
		v.doc.ed.SetTrack(chart.TrackID{Instrument: id, Difficulty: chart.Expert})
		v.doc.changed()
		tt.Frame()
		tt.Key(0, ui.Key1)
		tt.Image()
	}
	click(t, tt, "Play")
	time.Sleep(150 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if v.doc.pos.Peek() <= 0 {
		t.Error("the position did not move")
	}
	tt.Key(0, ui.KeySpace)
	if v.doc.player.playing {
		t.Error("space did not pause")
	}
}

// TestScreenshots renders the editor into SHOTS, for a look at it.
func TestScreenshots(t *testing.T) {
	out, song := os.Getenv("SHOTS"), os.Getenv("SHOT_SONG")
	if out == "" || song == "" {
		t.Skip("SHOTS and SHOT_SONG are not set")
	}
	v, tt, _ := openView(t, song)
	time.Sleep(3 * time.Second) // the waveform
	tt.Frame()
	v.doc.seek(30)
	tt.Frame()
	tt.Frame()
	for _, shot := range []struct {
		name       string
		instrument chart.Instrument
	}{{"guitar", chart.Guitar}, {"drums", chart.Drums}, {"vocals", chart.Vocals}} {
		id := chart.TrackID{Instrument: shot.instrument, Difficulty: chart.Expert}
		v.doc.ed.SetTrack(id)
		notes := v.doc.ed.Notes()
		at := v.doc.ed.Timing().Tick(30)
		var keys []editor.Key
		for _, n := range notes {
			if float64(n.Tick) > at && len(keys) < 3 {
				keys = append(keys, editor.Key{Tick: n.Tick, Lane: n.Lane})
			}
		}
		v.doc.ed.Select(keys, false)
		v.doc.changed()
		tt.Frame()
		tt.Frame()
		f, err := os.Create(filepath.Join(out, shot.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}
