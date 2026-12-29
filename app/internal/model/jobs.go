package model

// JobStage is the step a download job is in.
type JobStage string

// The job stages.
const (
	StageQueued      JobStage = "queued"
	StageResolving   JobStage = "resolving"
	StageDownloading JobStage = "downloading"
	StageExtracting  JobStage = "extracting"
	StageConverting  JobStage = "converting"
	StageInstalling  JobStage = "installing"
	StageDone        JobStage = "done"
	StageError       JobStage = "error"
	StageCanceled    JobStage = "canceled"
)

// DownloadJob is one entry of the download queue.
type DownloadJob struct {
	ID   string     `json:"id"`
	Song SongResult `json:"song"`
	// TargetSubfolder is inside Songs; empty means its root.
	TargetSubfolder string   `json:"targetSubfolder,omitzero"`
	Stage           JobStage `json:"stage"`
	// Progress is 0..1, or -1 when indeterminate.
	Progress    float64 `json:"progress"`
	Message     string  `json:"message,omitzero"`
	Error       string  `json:"error,omitzero"`
	InstallPath string  `json:"installPath,omitzero"`
	// KeepOriginal stores a Rock Band file without extracting or converting it.
	KeepOriginal bool `json:"keepOriginal,omitzero"`
}

// EnqueueOptions overrides settings for one queued song.
type EnqueueOptions struct {
	// Convert forces conversion.
	Convert  bool     `json:"convert,omitzero"`
	RBFormat RBFormat `json:"rbFormat,omitzero"`
}

// ChosenFile is a file picked in the open dialog.
type ChosenFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// FileMeta is the artist and title read from a local file.
type FileMeta struct {
	Artist string `json:"artist"`
	Title  string `json:"title"`
}
