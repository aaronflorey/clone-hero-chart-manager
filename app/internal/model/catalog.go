// Package model holds the types shared by the services and the UI.
package model

// Database is a chart source database.
type Database string

// The chart databases.
const (
	DatabaseRhythmVerse Database = "rhythmverse"
	DatabaseEnchor      Database = "enchor"
	DatabaseBoth        Database = "both"
)

// RhythmVerseSystem is the game system filter of RhythmVerse.
type RhythmVerseSystem string

// The RhythmVerse systems.
const (
	SystemCH  RhythmVerseSystem = "ch"
	SystemPS  RhythmVerseSystem = "ps"
	SystemRB3 RhythmVerseSystem = "rb3"
	SystemAll RhythmVerseSystem = "all"
)

// SortKey orders search results. SortDownloads is only known to RhythmVerse.
type SortKey string

// The sort keys.
const (
	SortRelevance SortKey = "relevance"
	SortTitle     SortKey = "title"
	SortArtist    SortKey = "artist"
	SortDownloads SortKey = "downloads"
	SortNewest    SortKey = "newest"
	SortLength    SortKey = "length"
)

// SortDir is a sort direction.
type SortDir string

// The sort directions.
const (
	SortAsc  SortDir = "asc"
	SortDesc SortDir = "desc"
)

// SortDefaultDir is the direction of each sort key unless the user flips it.
var SortDefaultDir = map[SortKey]SortDir{
	SortRelevance: SortDesc,
	SortTitle:     SortAsc,
	SortArtist:    SortAsc,
	SortDownloads: SortDesc,
	SortNewest:    SortDesc,
	SortLength:    SortDesc,
}

// InstrumentDifficulties holds the tier (0-6) of each charted instrument.
type InstrumentDifficulties struct {
	Guitar    *int `json:"guitar,omitzero"`
	Bass      *int `json:"bass,omitzero"`
	Drums     *int `json:"drums,omitzero"`
	Vocals    *int `json:"vocals,omitzero"`
	Keys      *int `json:"keys,omitzero"`
	ProGuitar *int `json:"proGuitar,omitzero"`
	ProBass   *int `json:"proBass,omitzero"`
	ProKeys   *int `json:"proKeys,omitzero"`
	GuitarGHL *int `json:"guitarghl,omitzero"`
	BassGHL   *int `json:"bassghl,omitzero"`
	Band      *int `json:"band,omitzero"`
}

// SongResult is a search result normalized across the databases.
type SongResult struct {
	// Key is a stable identifier for the UI.
	Key    string `json:"key"`
	FileID *int   `json:"fileId"`
	SongID *int   `json:"songId"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Year   *int   `json:"year"`
	Genre  string `json:"genre"`
	// LengthSeconds is the track length.
	LengthSeconds *float64               `json:"lengthSeconds"`
	AlbumArtURL   *string                `json:"albumArtUrl"`
	Difficulties  InstrumentDifficulties `json:"difficulties"`
	// ExpertOnly is nil when the source does not report it.
	ExpertOnly *bool `json:"expertOnly"`
	// Levels is the subset of "emhx" charted on any instrument, nil when unknown.
	Levels  *string `json:"levels"`
	Charter *string `json:"charter"`
	// Source is the file host.
	Source          *string  `json:"source"`
	GameFormat      *string  `json:"gameFormat"`
	GameFormats     []string `json:"gameFormats"`
	NeedsConversion bool     `json:"needsConversion"`
	// Official marks store-only DLC that cannot be downloaded.
	Official        bool    `json:"official"`
	DownloadURL     *string `json:"downloadUrl"`
	DownloadPageURL *string `json:"downloadPageUrl"`
	ExternalURL     *string `json:"externalUrl"`
	SizeBytes       *int64  `json:"sizeBytes"`
	Downloads       *int    `json:"downloads"`
	// DriveFolderURL is the charter's Google Drive folder (Chorus Encore only).
	DriveFolderURL *string `json:"driveFolderUrl,omitzero"`
	// UpdatedMs is when the chart was added or last changed, in ms since the epoch.
	UpdatedMs *int64 `json:"updatedMs,omitzero"`
}

// SearchResponse is one page of search results.
type SearchResponse struct {
	Songs []SongResult `json:"songs"`
	// TotalFiltered is the basis for pagination.
	TotalFiltered int `json:"totalFiltered"`
	// ResultCount is the number shown as "results found" when it differs from
	// TotalFiltered.
	ResultCount *int `json:"resultCount,omitzero"`
	Page        int  `json:"page"`
	Records     int  `json:"records"`
}

// SearchFilters are provider-independent server-side filters.
type SearchFilters struct {
	Genre      []string `json:"genre,omitzero"`
	Instrument []string `json:"instrument,omitzero"`
	Difficulty []string `json:"difficulty,omitzero"`
	Decade     []string `json:"decade,omitzero"`
	Year       []string `json:"year,omitzero"`
	SongLength []string `json:"songLength,omitzero"`
}

// FilterOption is one entry of a filter dropdown.
type FilterOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// FilterOptions fills the advanced search dropdowns.
type FilterOptions struct {
	Genre      []FilterOption `json:"genre"`
	Instrument []FilterOption `json:"instrument"`
	Difficulty []FilterOption `json:"difficulty"`
	Decade     []FilterOption `json:"decade"`
	Year       []FilterOption `json:"year"`
	SongLength []FilterOption `json:"songLength"`
}

// CatalogState is the state of the local metadata catalog.
type CatalogState string

// The catalog states.
const (
	CatalogEmpty   CatalogState = "empty"
	CatalogSyncing CatalogState = "syncing"
	CatalogReady   CatalogState = "ready"
)

// CatalogSourceStatus is the state of one catalog source.
type CatalogSourceStatus struct {
	Ready bool `json:"ready"`
	// Progress of the full build, 0..1.
	Progress float64 `json:"progress"`
}

// CatalogSources holds the status of both sources.
type CatalogSources struct {
	RV CatalogSourceStatus `json:"rv"`
	EN CatalogSourceStatus `json:"en"`
}

// CatalogCounts holds the row count of both sources.
type CatalogCounts struct {
	RV int `json:"rv"`
	EN int `json:"en"`
}

// CatalogStatus describes the local catalog.
type CatalogStatus struct {
	State CatalogState `json:"state"`
	// Usable is true once both sources are built.
	Usable bool `json:"usable"`
	// Progress of the running sync, 0..1.
	Progress float64        `json:"progress"`
	Sources  CatalogSources `json:"sources"`
	Counts   CatalogCounts  `json:"counts"`
	// LastSync is the last finished sync in ms since the epoch.
	LastSync *int64 `json:"lastSync"`
	// LongRun is set during a first build or a full refresh.
	LongRun bool `json:"longRun,omitzero"`
}

// ReductionsFilter restricts results by their lower difficulties.
type ReductionsFilter string

// ReductionsExpert keeps charts that only have Expert.
const ReductionsExpert ReductionsFilter = "expert"

// CatalogQuery is a query of the local catalog.
type CatalogQuery struct {
	// Text is a full-text search over title, artist and album.
	Text     string   `json:"text,omitzero"`
	Database Database `json:"database"`
	// System restricts RhythmVerse rows only.
	System      RhythmVerseSystem `json:"system"`
	GenreLabels []string          `json:"genreLabels,omitzero"`
	Year        []string          `json:"year,omitzero"`
	Decade      []string          `json:"decade,omitzero"`
	SongLength  []string          `json:"songLength,omitzero"`
	// Artist is an exact, case-insensitive artist name.
	Artist      string           `json:"artist,omitzero"`
	Charter     string           `json:"charter,omitzero"`
	Album       string           `json:"album,omitzero"`
	Instruments []string         `json:"instruments,omitzero"`
	DiffMin     *int             `json:"diffMin,omitzero"`
	DiffMax     *int             `json:"diffMax,omitzero"`
	Reductions  ReductionsFilter `json:"reductions,omitzero"`
	// Levels that a chart must all have ("e", "m", "h", "x").
	Levels       []string `json:"levels,omitzero"`
	DirectOnly   bool     `json:"directOnly,omitzero"`
	ExcludeOwned bool     `json:"excludeOwned,omitzero"`
	UpdatedFrom  *int64   `json:"updatedFrom,omitzero"`
	UpdatedTo    *int64   `json:"updatedTo,omitzero"`
	Sort         SortKey  `json:"sort,omitzero"`
	SortDir      SortDir  `json:"sortDir,omitzero"`
	Page         int      `json:"page"`
	Records      int      `json:"records"`
}

// GenreCount is a catalog genre and how many charts carry it.
type GenreCount struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// CatalogItem is one chart of a provider listing, as the catalog stores it.
type CatalogItem struct {
	// UID identifies the chart within its provider and survives updates.
	UID string `json:"uid"`
	// ModifiedMs is when the provider last changed the chart, in ms since the
	// epoch, or 0 when unknown.
	ModifiedMs int64      `json:"modifiedMs"`
	Song       SongResult `json:"song"`
}

// CatalogPage is one page of a provider listing, newest first.
type CatalogPage struct {
	Items []CatalogItem `json:"items"`
	// Found is the number of charts in the whole listing.
	Found int `json:"found"`
}
