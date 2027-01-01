package model

// LibProblem is what a broken song folder lacks.
type LibProblem string

// The library problems.
const (
	ProblemChart LibProblem = "chart"
	ProblemAudio LibProblem = "audio"
	ProblemBoth  LibProblem = "both"
)

// LibEntryType tells folders from files.
type LibEntryType string

// The entry types.
const (
	EntryDir  LibEntryType = "dir"
	EntryFile LibEntryType = "file"
)

// LibEntry is a folder or file in the library manager.
type LibEntry struct {
	Name    string       `json:"name"`
	Type    LibEntryType `json:"type"`
	IsSong  bool         `json:"isSong"`
	Problem LibProblem   `json:"problem,omitzero"`
	// Size is in bytes, 0 for folders.
	Size        int64   `json:"size"`
	MtimeMs     float64 `json:"mtimeMs"`
	BirthtimeMs float64 `json:"birthtimeMs"`
}

// LibListing is the content of one library folder.
type LibListing struct {
	Path    string     `json:"path"`
	Entries []LibEntry `json:"entries"`
	// Missing is set when the folder no longer exists.
	Missing bool `json:"missing,omitzero"`
}

// LibSongInfo is the metadata of a library song.
type LibSongInfo struct {
	Rel     string `json:"rel"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	Charter string `json:"charter"`
	Album   string `json:"album"`
	Genre   string `json:"genre"`
	Year    *int   `json:"year"`
	// Source is the game the song is from, "" when there is none.
	Source        string                 `json:"source"`
	LengthSeconds *float64               `json:"lengthSeconds"`
	Difficulties  InstrumentDifficulties `json:"difficulties"`
}

// SongDetail is an opened song.
type SongDetail struct {
	Info *LibSongInfo `json:"info"`
	// AlbumArt is a data URI.
	AlbumArt *string `json:"albumArt"`
}

// LibScanSong is a song found by a whole-library scan, without color tags.
type LibScanSong struct {
	Rel   string `json:"rel"`
	IsSNG bool   `json:"isSng"`
	// Guessed means artist and title come from the folder name.
	Guessed bool    `json:"guessed"`
	Title   string  `json:"title"`
	Artist  string  `json:"artist"`
	Album   string  `json:"album"`
	Genre   string  `json:"genre"`
	Year    *int    `json:"year"`
	Charter *string `json:"charter"`
	// Source is the game the song is from, "" when there is none.
	Source string `json:"source"`
}

// LibScan is the result of a whole-library scan.
type LibScan struct {
	// Root is "" for Songs or "::id" for another library folder.
	Root  string        `json:"root"`
	Songs []LibScanSong `json:"songs"`
	// Others is every other folder and file, so nothing gets moved onto it.
	Others []string `json:"others"`
}

// OrganizeMove moves one library item.
type OrganizeMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// LibBulkFailure is an item a bulk operation could not handle.
type LibBulkFailure struct {
	Rel   string `json:"rel"`
	Error string `json:"error"`
}

// RelocateResult reports a bulk move.
type RelocateResult struct {
	Moved  []OrganizeMove   `json:"moved"`
	Failed []LibBulkFailure `json:"failed"`
}

// ExistingKind is how a copied song matches one in the target folder.
type ExistingKind string

// The match kinds: same notes file, or same artist and title.
const (
	ExistingIdentical ExistingKind = "identical"
	ExistingSameSong  ExistingKind = "same-song"
)

// ExistingMatch is a copied or moved song that is already in the target folder.
type ExistingMatch struct {
	Rel string `json:"rel"`
	// Name of the copied folder.
	Name string `json:"name"`
	// Match is the name of the folder in the target.
	Match string       `json:"match"`
	Kind  ExistingKind `json:"kind"`
}

// ExtraFolderInfo is a chart folder outside Songs. ID prefixes the paths in it
// ("::id/...").
type ExtraFolderInfo struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Name string `json:"name"`
}

// SongMeta is the editable song.ini fields. A nil field is absent.
type SongMeta struct {
	Name    *string `json:"name,omitzero"`
	Artist  *string `json:"artist,omitzero"`
	Album   *string `json:"album,omitzero"`
	Genre   *string `json:"genre,omitzero"`
	Year    *string `json:"year,omitzero"`
	Charter *string `json:"charter,omitzero"`
}

// DupExtras is what a copy of a song has on top of the chart.
type DupExtras struct {
	Background bool `json:"background"`
	Highway    bool `json:"highway"`
	Video      bool `json:"video"`
	// Stems means separate instrument audio tracks.
	Stems    bool `json:"stems"`
	AlbumArt bool `json:"albumArt"`
}

// DupSong is one song of a duplicate group.
type DupSong struct {
	Rel     string    `json:"rel"`
	Name    string    `json:"name"`
	Artist  string    `json:"artist"`
	Title   string    `json:"title"`
	Charter string    `json:"charter"`
	Extras  DupExtras `json:"extras"`
}

// DupReason is why songs are grouped as duplicates.
type DupReason string

// The duplicate reasons: byte-identical, or versions of the same song.
const (
	DupIdentical DupReason = "identical"
	DupSameSong  DupReason = "same-song"
)

// DupGroup is a group of duplicate songs.
type DupGroup struct {
	Reason DupReason `json:"reason"`
	Songs  []DupSong `json:"songs"`
}

// PlaylistInfo is a setlist and its song count.
type PlaylistInfo struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// PlaylistSong is a setlist entry resolved against the library.
type PlaylistSong struct {
	Hash   string `json:"hash"`
	Artist string `json:"artist"`
	Title  string `json:"title"`
	Found  bool   `json:"found"`
	// Rel is set for found songs.
	Rel string `json:"rel,omitzero"`
}

// PlaylistAddResult reports adding songs to a setlist.
type PlaylistAddResult struct {
	Added       int `json:"added"`
	Skipped     int `json:"skipped"`
	MissingHash int `json:"missingHash"`
	Total       int `json:"total"`
}
