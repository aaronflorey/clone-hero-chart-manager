package chart

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// Parse reads the notes of a file, told apart by its content.
func Parse(data []byte, opts Options) (*Song, error) {
	if len(data) >= 4 && string(data[:4]) == "MThd" {
		return ParseMIDI(data, opts)
	}
	return ParseChart(data, opts)
}

// SongIni is what song.ini says about reading the notes and playing them.
type SongIni struct {
	Options Options
	Name    string
	Artist  string
	// Delay is the delay of the audio in seconds, 0 when not given.
	Delay float64
	// FiveLane marks drums with five pads rather than four.
	FiveLane bool
}

// ReadSongIni reads the song.ini of a folder, which may not exist.
func ReadSongIni(folder string) SongIni {
	var ini SongIni
	data, err := os.ReadFile(filepath.Join(folder, "song.ini"))
	if err != nil {
		return ini
	}
	// The encoding follows a byte order mark, and is UTF-8 without one.
	text, _, err := transform.Bytes(unicode.BOMOverride(unicode.UTF8.NewDecoder()), data)
	if err != nil {
		return ini
	}
	for line := range strings.Lines(string(text)) {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		number, _ := strconv.ParseInt(value, 10, 64)
		truth := value == "1" || strings.EqualFold(value, "true")
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "name":
			ini.Name = value
		case "artist":
			ini.Artist = value
		case "delay":
			if number >= -600_000 && number <= 600_000 {
				ini.Delay = float64(number) / 1000
			}
		case "hopo_frequency":
			if number > 0 {
				ini.Options.HOPOFrequency = number
			}
		case "eighthnote_hopo":
			ini.Options.EighthNoteHOPO = truth
		case "multiplier_note", "star_power_note":
			ini.Options.MultiplierNote = int(number)
		case "five_lane_drums":
			ini.FiveLane = truth
		}
	}
	return ini
}

// FindNotes returns the notes file of a folder, notes.chart first as the rest
// of the app does, or "" when it has none.
func FindNotes(folder string) (string, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return "", err
	}
	for _, want := range []string{FormatChart.FileName(), FormatMIDI.FileName()} {
		for _, e := range entries {
			if !e.IsDir() && strings.EqualFold(e.Name(), want) {
				return filepath.Join(folder, e.Name()), nil
			}
		}
	}
	return "", nil
}

// MaxFileSize bounds a notes file. Real ones are a few megabytes at most.
const MaxFileSize = 32 << 20

// Load reads a notes file with the options of the song.ini beside it.
func Load(path string) (*Song, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > MaxFileSize {
		return nil, errors.New("the chart file is too large")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := Parse(data, ReadSongIni(filepath.Dir(path)).Options)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return s, nil
}

// BackupSuffix names the copy of a notes file as it was before the first save.
const BackupSuffix = ".bak"

// Backup copies the file at path beside itself, unless a copy is already there:
// that one is the older, unedited chart.
func Backup(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path+BackupSuffix, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		// A cut off copy would pass for the original later.
		return errors.Join(err, os.Remove(path+BackupSuffix))
	}
	return nil
}
