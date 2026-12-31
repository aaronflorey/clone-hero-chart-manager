// Package editorui is the window of the chart editor, drawn with MyGo's native
// UI: a note grid, a highway that plays the chart, and the song's audio.
package editorui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/natefinch/atomic"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/audio"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chart"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/editor"
)

// stamp tells whether a file changed since it was read.
type stamp struct {
	size    int64
	modTime time.Time
}

func stampOf(path string) (stamp, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return stamp{}, nil
	}
	if err != nil {
		return stamp{}, err
	}
	return stamp{info.Size(), info.ModTime()}, nil
}

// session is one chart opened for editing.
type session struct {
	folder, path string
	ed           *editor.Editor
	ini          chart.SongIni
	stems        []string
	stamp        stamp
	// created means there was no notes file yet.
	created bool
}

// errChangedOnDisk stops a save from undoing what another program wrote.
var errChangedOnDisk = errors.New("the chart file changed on disk since it was opened")

// openSession opens the chart of a song folder, or the notes file given. A
// folder with audio and no notes starts a new chart.
func openSession(path string) (*session, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	folder, file := path, ""
	if !info.IsDir() {
		folder, file = filepath.Dir(path), path
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".sng" {
			return nil, errors.New("unpack this .sng into a folder first, from My Library")
		}
		if ext != ".chart" && ext != ".mid" {
			return nil, errors.New("open a .chart or .mid file, or a song folder")
		}
	}
	s := &session{folder: folder, path: file, ini: chart.ReadSongIni(folder)}
	if s.stems, err = audio.Stems(folder); err != nil {
		return nil, err
	}
	if s.path == "" {
		if s.path, err = chart.FindNotes(folder); err != nil {
			return nil, err
		}
	}
	var song *chart.Song
	if s.path == "" {
		if len(s.stems) == 0 {
			return nil, errors.New("this folder has no notes.chart, notes.mid or audio")
		}
		song = chart.New(s.name())
		s.path = filepath.Join(folder, chart.FormatChart.FileName())
		s.created = true
	} else {
		// Stamped before reading, so a change during the read is noticed.
		if s.stamp, err = stampOf(s.path); err != nil {
			return nil, err
		}
		if song, err = chart.Load(s.path); err != nil {
			return nil, err
		}
	}
	s.ed = editor.New(song)
	return s, nil
}

// name is what the song is called.
func (s *session) name() string {
	if s.ini.Name != "" {
		return plain(s.ini.Name)
	}
	return filepath.Base(s.folder)
}

// title is the song with its artist.
func (s *session) title() string {
	if s.ini.Artist != "" {
		return plain(s.ini.Artist) + " - " + s.name()
	}
	return s.name()
}

// modified reports whether there is something to save.
func (s *session) modified() bool { return s.created || s.ed.Modified() }

// offset is how far in seconds the audio runs ahead of the chart: song.ini's
// delay, or else the offset in the chart.
func (s *session) offset() float64 {
	if s.ini.Delay != 0 {
		return s.ini.Delay
	}
	return s.ed.Song.Offset
}

// save writes the chart, keeping a copy of the file as it was before the first
// edit. Without overwrite it refuses when the file changed under the editor.
func (s *session) save(overwrite bool) error {
	now, err := stampOf(s.path)
	if err != nil {
		return err
	}
	if now != s.stamp && !overwrite {
		return errChangedOnDisk
	}
	data, err := s.ed.Song.Bytes()
	if err != nil {
		return fmt.Errorf("encode the chart: %w", err)
	}
	// Never put a file on disk that cannot be opened again.
	if _, err := chart.Parse(data, s.ini.Options); err != nil {
		return fmt.Errorf("the encoded chart does not read back: %w", err)
	}
	if !s.created {
		if err := chart.Backup(s.path); err != nil {
			return fmt.Errorf("back up the chart: %w", err)
		}
	}
	if err := atomic.WriteFile(s.path, strings.NewReader(string(data))); err != nil {
		return fmt.Errorf("write the chart: %w", err)
	}
	if now == (stamp{}) {
		// A new file takes the narrow permissions of the temporary one.
		if err := os.Chmod(s.path, 0o644); err != nil {
			return err
		}
	}
	if s.stamp, err = stampOf(s.path); err != nil {
		return err
	}
	s.ed.Saved()
	s.created = false
	return s.writeSongIni()
}

// writeSongIni gives a new song folder the song.ini games list it by.
func (s *session) writeSongIni() error {
	path := filepath.Join(s.folder, "song.ini")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "[song]\r\nname = %s\r\n", s.name())
	return errors.Join(err, f.Close())
}
