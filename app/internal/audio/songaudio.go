package audio

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// mimeTypes lists the extensions Clone Hero keeps audio in.
var mimeTypes = map[string]string{
	".ogg":  "audio/ogg",
	".opus": "audio/ogg",
	".mp3":  "audio/mpeg",
	".wav":  "audio/wav",
}

var (
	// A preview file is a finished clip that replaces the stems.
	previewName = regexp.MustCompile(`(?i)^preview\.`)
	// The crowd track is audience noise, not part of the mix. All other files
	// are stems of one song and play at once.
	excludedStem = regexp.MustCompile(`(?i)^crowd`)
	previewStart = regexp.MustCompile(`(?i)(?:^|[\r\n\x{2028}\x{2029}])[` + songid.SpaceClass + `]*preview_start_time[` +
		songid.SpaceClass + `]*=[` + songid.SpaceClass + `]*(-?\d+)`)
)

// extension is the lower-case extension of a path; a dot file has none.
func extension(path string) string {
	name := filepath.Base(path)
	ext := filepath.Ext(name)
	if ext == name {
		return ""
	}
	return strings.ToLower(ext)
}

// SongAudio lists the audio of a song folder, given relative to the library. A
// finished preview clip is used alone; otherwise all stems are returned, to be
// played at once. A folder that cannot be read has no tracks.
func (s *Service) SongAudio(rel string) model.SongAudio {
	empty := model.SongAudio{Tracks: []model.SongAudioTrack{}}
	folder, names, preview, err := s.songFiles(rel)
	if err != nil {
		slog.Warn("list song audio", "rel", rel, "error", err)
		return empty
	}
	if len(names) == 0 {
		return empty
	}
	audio := model.SongAudio{Tracks: make([]model.SongAudioTrack, len(names))}
	for i, name := range names {
		audio.Tracks[i] = model.SongAudioTrack{
			Name: strings.ToValidUTF8(name, "\uFFFD"),
			URL:  s.URL(filepath.Join(folder, name)),
		}
	}
	// A preview clip starts at its beginning.
	if !preview {
		audio.PreviewStartMs = readPreviewStart(folder)
	}
	return audio
}

// songFiles returns a song folder and the names of the files that make up its
// mix. preview means the mix is a finished preview clip.
func (s *Service) songFiles(rel string) (folder string, names []string, preview bool, err error) {
	if s.opts.Config.Get().SongsDir == "" {
		return "", nil, false, errors.New("Songs library is not set")
	}
	resolved, err := s.opts.Roots.Resolve(rel)
	if err != nil {
		return "", nil, false, err
	}
	entries, err := os.ReadDir(resolved.Abs)
	if err != nil {
		return "", nil, false, err
	}
	var all []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && mimeTypes[extension(entry.Name())] != "" {
			all = append(all, entry.Name())
		}
	}
	if i := slices.IndexFunc(all, previewName.MatchString); i >= 0 {
		return resolved.Abs, all[i : i+1], true, nil
	}
	names = slices.DeleteFunc(all, excludedStem.MatchString)
	// UTF-16 order: stored signatures list the files in it.
	slices.SortFunc(names, func(a, b string) int {
		return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
	})
	return resolved.Abs, names, false, nil
}

// readPreviewStart is preview_start_time of song.ini in milliseconds, or nil.
// Some tools write -1 for "none", so only positive values count.
func readPreviewStart(folder string) *int {
	path := filepath.Join(folder, "song.ini")
	text, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("read preview start", "path", path, "error", err)
		}
		return nil
	}
	match := previewStart.FindSubmatch(text)
	if match == nil {
		return nil
	}
	ms, err := strconv.Atoi(string(match[1]))
	if err != nil || ms <= 0 {
		return nil
	}
	return &ms
}

// signature identifies the audio files of a song as name:size:mtime, so that a
// cached loudness is dropped when they change. It is "" for a song without
// usable audio. Stored in the catalog: the format must not change.
func (s *Service) signature(rel string) string {
	folder, names, _, err := s.songFiles(rel)
	if err != nil {
		slog.Warn("sign song audio", "rel", rel, "error", err)
		return ""
	}
	parts := make([]string, len(names))
	for i, name := range names {
		if !utf8.ValidString(name) {
			slog.Warn("sign song audio: file name is not UTF-8", "rel", rel, "name", name)
			return ""
		}
		info, err := os.Stat(filepath.Join(folder, name))
		if err != nil {
			slog.Warn("sign song audio", "rel", rel, "error", err)
			return ""
		}
		// Milliseconds with a fraction, rounded half up.
		modified := info.ModTime()
		ms := float64(modified.Unix())*1e3 + float64(modified.Nanosecond())/1e6
		parts[i] = fmt.Sprintf("%s:%d:%d", name, info.Size(), int64(math.Floor(ms+0.5)))
	}
	return strings.Join(parts, "|")
}

// LoudnessCache stores measured loudness by song folder.
type LoudnessCache interface {
	// Loudness returns the stored measurement, and ok false if there is none.
	Loudness(rel string) (loudness model.Loudness, signature string, ok bool, err error)
	SetLoudness(rel string, loudness model.Loudness, signature string) error
}

// CachedLoudness returns the stored loudness of a song, or nil if there is none
// or its audio files have changed since it was measured.
func (s *Service) CachedLoudness(rel string) (*model.Loudness, error) {
	signature := s.signature(rel)
	if signature == "" {
		return nil, nil
	}
	loudness, stored, ok, err := s.opts.Cache.Loudness(rel)
	if err != nil {
		return nil, fmt.Errorf("read loudness of %q: %w", rel, err)
	}
	if !ok || stored != signature {
		return nil, nil
	}
	return &loudness, nil
}

// StoreLoudness caches the loudness of a song for its current audio files. A
// song without usable audio is not stored.
func (s *Service) StoreLoudness(rel string, loudness model.Loudness) error {
	signature := s.signature(rel)
	if signature == "" {
		return nil
	}
	if err := s.opts.Cache.SetLoudness(rel, loudness, signature); err != nil {
		return fmt.Errorf("store loudness of %q: %w", rel, err)
	}
	return nil
}
