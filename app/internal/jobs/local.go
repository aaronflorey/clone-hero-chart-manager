package jobs

import (
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/fetch"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// localScheme marks the download link of a job that takes a file from disk.
const localScheme = "local-file://"

// knownInputRe is what is cut off a name. Not any extension: that would mangle
// folder names with a dot, such as "Mr. Big - To Be With You".
var knownInputRe = regexp.MustCompile(`\.(?:` + strings.Join([]string{
	songid.FoldASCII("zip"), songid.FoldASCII("rar"), songid.FoldASCII("7z"), songid.FoldASCII("sng"),
	songid.FoldASCII("rb3con"), songid.FoldASCII("con"), songid.FoldASCII("dtx"), songid.FoldASCII("gda"),
	songid.FoldASCII("chart"), songid.FoldASCII("mid"),
}, "|") + `)$`)

// EnqueueLocal queues a file or folder of the user's disk, such as a manual
// download, and returns the job ID.
func (m *Manager) EnqueueLocal(path string, song model.SongResult, subfolder string) string {
	song = cloneSong(song)
	url := localScheme + path
	song.DownloadURL = &url
	if song.Source == nil || *song.Source == "" {
		source := "Local file"
		song.Source = &source
	}
	return m.add(model.DownloadJob{Song: song, TargetSubfolder: subfolder})
}

// EnqueueLocalBatch queues dropped files and folders and returns the job IDs. A
// folder with archives stands for each of them, any other folder for itself
// (loose songs, DTXMania, Rock Band or .sng files).
func (m *Manager) EnqueueLocalBatch(paths []string, subfolder string) []string {
	var inputs []string
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			slog.Warn("skipping a dropped path", "path", path, "error", err)
			continue
		}
		switch {
		case info.IsDir():
			archives, err := fetch.FindArchiveFiles(m.ctx, path)
			if err != nil {
				slog.Info("stopped looking through a dropped folder", "path", path, "error", err)
				continue
			}
			if len(archives) > 0 {
				inputs = append(inputs, archives...)
			} else {
				inputs = append(inputs, path)
			}
		case info.Mode().IsRegular():
			inputs = append(inputs, path)
		default:
			slog.Warn("skipping a dropped path that is no file or folder", "path", path)
		}
	}
	ids := make([]string, 0, len(inputs))
	for _, input := range inputs {
		ids = append(ids, m.EnqueueLocal(input, localSong(input), subfolder))
	}
	return ids
}

// localSong describes a dropped input. Its name is usually "Artist - Title";
// without splitting it the folder would become "Unknown artist - Artist - Title".
func localSong(path string) model.SongResult {
	base := songid.Trim(knownInputRe.ReplaceAllString(filepath.Base(path), ""))
	artist, title := "Unknown artist", base
	if title == "" {
		title = "Unknown title"
	}
	if before, after, found := strings.Cut(base, " - "); found && before != "" && after != "" {
		if artist = songid.Trim(before); artist == "" {
			artist = "Unknown artist"
		}
		if title = songid.Trim(after); title == "" {
			title = base
		}
	}
	source := "Local file"
	return model.SongResult{
		Key:         "local:" + path,
		Title:       title,
		Artist:      artist,
		Source:      &source,
		GameFormats: []string{},
	}
}
