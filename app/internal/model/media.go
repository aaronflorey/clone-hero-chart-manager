package model

import (
	"encoding/json"
	"math"
)

// PlayerTrack is one item of the player queue.
type PlayerTrack struct {
	// Rel is the song folder relative to the library.
	Rel    string `json:"rel"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	// LengthSeconds is null when the song's song.ini does not say.
	LengthSeconds *float64 `json:"lengthSeconds"`
}

// PreviewSource is the service a preview clip came from.
type PreviewSource string

// The preview services.
const (
	PreviewITunes PreviewSource = "itunes"
	PreviewDeezer PreviewSource = "deezer"
)

// PreviewReason is why there is no preview.
type PreviewReason string

// The preview failures.
const (
	PreviewNotFound PreviewReason = "notfound"
	PreviewError    PreviewReason = "error"
)

// PreviewResult is a 30 s clip of the official recording.
type PreviewResult struct {
	OK            bool          `json:"ok"`
	Mime          string        `json:"mime,omitzero"`
	Data          []byte        `json:"data,omitzero"`
	MatchedArtist string        `json:"matchedArtist,omitzero"`
	MatchedTitle  string        `json:"matchedTitle,omitzero"`
	Source        PreviewSource `json:"source,omitzero"`
	Reason        PreviewReason `json:"reason,omitzero"`
}

// SNGPreview is a preview cut from a .sng chart.
type SNGPreview struct {
	Data []byte `json:"data"`
	Mime string `json:"mime"`
	// FromStart means the chart has no preview_start_time.
	FromStart bool `json:"fromStart"`
}

// SongAudioTrack is one audio file of a library song.
type SongAudioTrack struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// SongAudio is the audio of a library song. All tracks play at once.
type SongAudio struct {
	Tracks         []SongAudioTrack `json:"tracks"`
	PreviewStartMs *int             `json:"previewStartMs"`
}

// Loudness is a measured song loudness.
type Loudness struct {
	LUFS float64 `json:"lufs"`
	Peak float64 `json:"peak"`
}

// MarshalJSON writes the -Inf loudness of silence as null, which JSON can hold.
func (l Loudness) MarshalJSON() ([]byte, error) {
	var lufs *float64
	if !math.IsInf(l.LUFS, 0) {
		lufs = &l.LUFS
	}
	return json.Marshal(struct {
		LUFS *float64 `json:"lufs"`
		Peak float64  `json:"peak"`
	}{lufs, l.Peak})
}
