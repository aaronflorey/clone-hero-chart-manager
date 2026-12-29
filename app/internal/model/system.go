package model

// PlaylistTrack is a song of an imported streaming playlist.
type PlaylistTrack struct {
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	DurationMs *int64 `json:"durationMs"`
}

// PlaylistResolveError is why a playlist could not be loaded.
type PlaylistResolveError string

// The playlist failures.
const (
	PlaylistNotAPlaylist PlaylistResolveError = "not-a-playlist"
	PlaylistNotFound     PlaylistResolveError = "not-found"
	PlaylistEmpty        PlaylistResolveError = "empty"
	PlaylistNetwork      PlaylistResolveError = "network"
	PlaylistParse        PlaylistResolveError = "parse"
	PlaylistUnknown      PlaylistResolveError = "unknown"
)

// PlaylistSource is the service of an imported playlist.
type PlaylistSource string

// PlaylistSpotify is a Spotify playlist.
const PlaylistSpotify PlaylistSource = "spotify"

// PlaylistResolveResult is either a loaded playlist (OK, with Source, Name,
// Tracks and Truncated set) or a failure (Error).
type PlaylistResolveResult struct {
	OK     bool           `json:"ok"`
	Source PlaylistSource `json:"source,omitzero"`
	Name   *string        `json:"name,omitzero"`
	// Tracks must be non-nil on success.
	Tracks []PlaylistTrack `json:"tracks,omitzero"`
	// Truncated means the source probably cut a longer playlist.
	Truncated *bool                `json:"truncated,omitzero"`
	Error     PlaylistResolveError `json:"error,omitzero"`
}

// Game is a supported rhythm game.
type Game string

// The games.
const (
	GameCloneHero Game = "clone-hero"
	GameYARG      Game = "yarg"
)

// BringToFrontResult reports switching to a game.
type BringToFrontResult struct {
	OK    bool   `json:"ok"`
	Game  Game   `json:"game,omitzero"`
	Error string `json:"error,omitzero"`
}

// ExeStatus is the detected location of a game.
type ExeStatus struct {
	Path         *string `json:"path"`
	AutoDetected bool    `json:"autoDetected"`
}

// UpdateInfo compares the installed version with the latest release.
type UpdateInfo struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	HasUpdate bool   `json:"hasUpdate"`
	URL       string `json:"url"`
}

// UpdateAvailable announces a new version.
type UpdateAvailable struct {
	Version string `json:"version"`
	// CanAutoUpdate is false for builds that can only link to the release.
	CanAutoUpdate bool   `json:"canAutoUpdate"`
	URL           string `json:"url,omitzero"`
}

// UpdateStatus is the outcome of a manual update check.
type UpdateStatus string

// The update check outcomes.
const (
	UpdateStatusAvailable UpdateStatus = "available"
	UpdateStatusUpToDate  UpdateStatus = "uptodate"
	UpdateStatusError     UpdateStatus = "error"
)

// UpdateCheckResult reports a manual update check.
type UpdateCheckResult struct {
	Status UpdateStatus `json:"status"`
	// Version is the new one when available, the current one when up to date.
	Version       string `json:"version,omitzero"`
	CanAutoUpdate *bool  `json:"canAutoUpdate,omitzero"`
	URL           string `json:"url,omitzero"`
}

// UpdateDownloadResult reports starting an update download.
type UpdateDownloadResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitzero"`
}

// UpdateProgress is the download progress of an update.
type UpdateProgress struct {
	Percent float64 `json:"percent"`
}

// UpdateDownloaded announces an update that is ready to install.
type UpdateDownloaded struct {
	Version string `json:"version"`
}

// ReleaseNotes are the notes of one release.
type ReleaseNotes struct {
	Version string `json:"version"`
	Name    string `json:"name"`
	// Body is Markdown.
	Body string `json:"body"`
	URL  string `json:"url"`
	// Date is the ISO publication date.
	Date string `json:"date,omitzero"`
}
