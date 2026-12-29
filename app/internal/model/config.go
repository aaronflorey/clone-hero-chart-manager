package model

// ReminderPosition is the screen corner of the reminder pill.
type ReminderPosition string

// The reminder corners.
const (
	ReminderTopLeft     ReminderPosition = "top-left"
	ReminderTopRight    ReminderPosition = "top-right"
	ReminderBottomLeft  ReminderPosition = "bottom-left"
	ReminderBottomRight ReminderPosition = "bottom-right"
)

// LibraryView is how Library shows songs.
type LibraryView string

// The library views.
const (
	LibraryCards LibraryView = "cards"
	LibraryList  LibraryView = "list"
)

// LibraryTool is a tool shown in place of the folder list.
type LibraryTool string

// The library tools.
const (
	ToolSetlists   LibraryTool = "setlists"
	ToolDuplicates LibraryTool = "duplicates"
	ToolCleanup    LibraryTool = "cleanup"
	ToolOrganize   LibraryTool = "organize"
)

// EncoreFormat is how a Chorus Encore chart is stored.
type EncoreFormat string

// The Encore formats: an extracted song folder, or the .sng file as it is.
const (
	EncoreFolder EncoreFormat = "folder"
	EncoreSNG    EncoreFormat = "sng"
)

// RBFormat is what happens to a Rock Band chart.
type RBFormat string

// The Rock Band formats: convert to a Clone Hero chart, or keep the file.
const (
	RBConvert  RBFormat = "convert"
	RBOriginal RBFormat = "original"
)

// DeleteMode is what happens to deleted folders.
type DeleteMode string

// The delete modes.
const (
	DeleteTrash     DeleteMode = "trash"
	DeletePermanent DeleteMode = "permanent"
)

// SortOrder is the direction of the Library sort.
type SortOrder int

// The Library sort directions.
const (
	Ascending  SortOrder = 1
	Descending SortOrder = -1
)

// HotkeyConfig holds the global shortcuts.
type HotkeyConfig struct {
	ToggleOverlay string `json:"toggleOverlay"`
}

// LibrarySort is the last Library sort.
type LibrarySort struct {
	Key string    `json:"key"`
	Dir SortOrder `json:"dir"`
}

// LibraryLast is the Library screen to restore.
type LibraryLast struct {
	Cwd         string       `json:"cwd"`
	Tool        *LibraryTool `json:"tool"`
	FiltersOpen bool         `json:"filtersOpen"`
	AllSongs    bool         `json:"allSongs,omitzero"`
}

// WindowState is the last main window geometry in device-independent pixels.
type WindowState struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximized bool `json:"maximized"`
}

// AppConfig is the persisted user settings.
type AppConfig struct {
	SongsDir string `json:"songsDir"`
	C3BinDir string `json:"c3BinDir"`
	// Database and System are the last search choice.
	Database   Database          `json:"database"`
	System     RhythmVerseSystem `json:"system"`
	HideOwned  bool              `json:"hideOwned"`
	DirectOnly bool              `json:"directOnly"`
	// NormalizeLoudness evens out player loudness with a constant gain.
	NormalizeLoudness bool `json:"normalizeLoudness"`
	// OnyxPath is the Onyx CLI used to convert Rock Band files; empty if unset.
	OnyxPath string `json:"onyxPath"`
	// CHExePath and YARGExePath are manual game paths; empty means auto-detect.
	CHExePath      string       `json:"chExePath"`
	YARGExePath    string       `json:"yargExePath"`
	RecordsPerPage int          `json:"recordsPerPage"`
	UIScale        float64      `json:"uiScale"`
	Hotkeys        HotkeyConfig `json:"hotkeys"`
	ShowTips       bool         `json:"showTips"`
	ReduceMotion   bool         `json:"reduceMotion"`
	CompactRows    bool         `json:"compactRows"`
	SidebarCompact bool         `json:"sidebarCompact"`
	// PreviewVolume is 0..1.
	PreviewVolume    float64          `json:"previewVolume"`
	ShowReminder     bool             `json:"showReminder"`
	ReminderPosition ReminderPosition `json:"reminderPosition"`
	// DupMoveDir is the last folder duplicates were moved to.
	DupMoveDir           string   `json:"dupMoveDir"`
	DupPreferInstruments []string `json:"dupPreferInstruments"`
	// ExtraFolders are absolute paths of chart folders outside Songs.
	ExtraFolders   []string `json:"extraFolders"`
	SetlistCompact bool     `json:"setlistCompact"`
	// FolderTemplate names and places chart folders.
	FolderTemplate string `json:"folderTemplate"`
	// AutoTargetFolder skips the target folder dialog.
	AutoTargetFolder bool        `json:"autoTargetFolder"`
	AutoCheckUpdates bool        `json:"autoCheckUpdates"`
	LibraryView      LibraryView `json:"libraryView"`
	LibrarySort      LibrarySort `json:"librarySort"`
	// LibraryLast and WindowState are nil until first saved.
	LibraryLast            *LibraryLast `json:"libraryLast"`
	WindowState            *WindowState `json:"windowState"`
	EncoreFormat           EncoreFormat `json:"encoreFormat"`
	DownloadVideos         bool         `json:"downloadVideos"`
	RBFormat               RBFormat     `json:"rbFormat"`
	MaxConcurrentDownloads int          `json:"maxConcurrentDownloads"`
	AutoClearFinished      bool         `json:"autoClearFinished"`
	DeleteMode             DeleteMode   `json:"deleteMode"`
}
