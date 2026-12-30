package jobs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"

	"github.com/auron-labs/mygo/framework/errorreport"
	cp "github.com/otiai10/copy"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/fetch"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sng"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// result is how a job that succeeded ends.
type result struct{ message, installPath string }

// run takes a job to its end and removes what it left in the temp folder.
func (m *Manager) run(ctx context.Context, job model.DownloadJob) {
	tmp, err := os.MkdirTemp("", "chsd-")
	var done result
	if err == nil {
		defer func() {
			if err := os.RemoveAll(tmp); err != nil {
				slog.Warn("removing a temporary directory", "job", job.ID, "path", tmp, "error", err)
			}
		}()
		done, err = m.processRecovering(ctx, tmp, job)
	}

	switch {
	case err == nil:
		m.update(job.ID, func(j *model.DownloadJob) {
			j.Stage, j.Progress, j.Message, j.InstallPath = model.StageDone, 1, done.message, done.installPath
		})
	// Whatever failed after a cancellation failed because of it.
	case ctx.Err() != nil:
		slog.Info("download canceled", "job", job.ID, "song", job.Song.Key, "error", err)
		m.setStage(job.ID, model.StageCanceled, "Canceled", -1)
	default:
		level := slog.LevelError
		// A panic is already reported, with its stack.
		if errors.As(err, new(panicError)) {
			level = slog.LevelWarn
		}
		slog.Log(ctx, level, "download job failed", "job", job.ID, "song", job.Song.Key, "url", link(job.Song), "error", err)
		m.update(job.ID, func(j *model.DownloadJob) {
			j.Stage, j.Progress, j.Error = model.StageError, -1, err.Error()
		})
	}
}

type panicError struct{ value any }

func (e panicError) Error() string { return fmt.Sprintf("Unexpected error: %v", e.value) }

// processRecovering is process, with a panic, say from a parser fed a damaged
// file, failing the job instead of ending the app.
func (m *Manager) processRecovering(ctx context.Context, tmp string, job model.DownloadJob) (done result, err error) {
	defer func() {
		if p := recover(); p != nil {
			errorreport.CapturePanic(p, "jobs.run", "jobs")
			slog.Warn("download job panicked", "job", job.ID, "panic", p, "stack", string(debug.Stack()))
			done, err = result{}, panicError{p}
		}
	}()
	return m.process(ctx, tmp, job)
}

// link is where a song is downloaded from, or "".
func link(song model.SongResult) string {
	for _, u := range []*string{song.DownloadURL, song.DownloadPageURL} {
		if u != nil && *u != "" {
			return *u
		}
	}
	return ""
}

func (m *Manager) process(ctx context.Context, tmp string, job model.DownloadJob) (result, error) {
	if err := ctx.Err(); err != nil {
		return result{}, err
	}
	url := link(job.Song)
	if url == "" {
		return result{}, errors.New("Missing download link")
	}
	if strings.Contains(url, "marketplace.xbox.com") {
		return result{}, errors.New("This is official DLC (Xbox Marketplace link) — cannot be downloaded.")
	}

	// workDir is where the song content is; skipped are damaged cosmetic files.
	workDir := tmp
	var skipped []string
	var err error
	localPath, local := strings.CutPrefix(url, localScheme)
	switch {
	case local:
		workDir, skipped, err = m.takeLocal(ctx, tmp, job, localPath)
	case fetch.IsDriveFolder(url):
		workDir, err = m.downloadFolder(ctx, tmp, job.ID, url)
	default:
		path := filepath.Join(tmp, fetch.GuessFileName(url))
		var serverName string
		if serverName, err = m.download(ctx, job.ID, url, path); err != nil {
			break
		}
		// A Rock Band original is stored as downloaded, without unpacking it.
		if job.KeepOriginal && (job.Song.NeedsConversion || fetch.IsConFile(path)) && !fetch.IsHTMLFile(path) {
			return m.saveOriginal(ctx, job, path, serverName)
		}
		keepSNG := m.opts.Config.Get().EncoreFormat == model.EncoreSNG
		workDir, skipped, err = m.unpack(ctx, tmp, job, path, keepSNG,
			"The link returned a web page, not a song file. Open the page in your browser to download it manually.")
	}
	if err != nil {
		return result{}, err
	}

	// Conversion takes minutes, so this is checked first.
	if err := ctx.Err(); err != nil {
		return result{}, err
	}
	cons, err := fetch.FindConFiles(ctx, workDir)
	if err != nil {
		return result{}, err
	}
	// The package was hidden in an archive, so the database did not say that
	// this is a Rock Band song.
	if len(cons) > 0 && job.KeepOriginal {
		return m.saveOriginals(job, cons)
	}
	source, err := m.convert(ctx, tmp, job.ID, workDir, cons)
	if err != nil {
		return result{}, err
	}

	// The last chance to cancel: installing is short and is not interrupted.
	if err := ctx.Err(); err != nil {
		return result{}, err
	}
	m.setStage(job.ID, model.StageInstalling, "Installing into library…", -1)
	// Files the user dropped are theirs and stay whole.
	if !local && !m.opts.Config.Get().DownloadVideos {
		if err := removeVideos(source); err != nil {
			return result{}, fmt.Errorf("remove background videos: %w", err)
		}
	}
	installed, err := m.opts.Library.Install(source, job.Song, job.TargetSubfolder)
	if err != nil {
		return result{}, err
	}
	message := fmt.Sprintf("Done (%d %s)", len(installed), plural(len(installed), "song"))
	if len(skipped) > 0 {
		message += ", skipped corrupted " + strings.Join(skipped, ", ")
	}
	return result{message, first(installed)}, nil
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func first(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	return paths[0]
}

// takeLocal prepares a file or folder of the user's disk.
func (m *Manager) takeLocal(ctx context.Context, tmp string, job model.DownloadJob, localPath string) (string, []string, error) {
	info, err := os.Stat(localPath)
	if err != nil {
		slog.Warn("local file cannot be read", "job", job.ID, "path", localPath, "error", err)
		return "", nil, fmt.Errorf("Local file no longer exists: %s", localPath)
	}
	// A folder is only read, so it is used where it is.
	if info.IsDir() {
		return localPath, nil, nil
	}
	path := filepath.Join(tmp, filepath.Base(localPath))
	follow := cp.Options{OnSymlink: func(string) cp.SymlinkAction { return cp.Deep }}
	if err := cp.Copy(localPath, path, follow); err != nil {
		return "", nil, fmt.Errorf("copy %s: %w", localPath, err)
	}
	return m.unpack(ctx, tmp, job, path, false, "Dropped file looks like a web page, not a song.")
}

func (m *Manager) downloadFolder(ctx context.Context, tmp, id, url string) (string, error) {
	m.setStage(id, model.StageDownloading, "Downloading Google Drive folder…", -1)
	dir := filepath.Join(tmp, "folder")
	err := m.opts.Fetch.DownloadDriveFolder(ctx, url, dir, func(p fetch.Progress) {
		message := ""
		if p.FileName != "" {
			message = "Downloading " + p.FileName
		}
		m.setStage(id, model.StageDownloading, message, p.Progress)
	})
	return dir, err
}

// download saves url as path and returns the file name the server gave.
func (m *Manager) download(ctx context.Context, id, url, path string) (string, error) {
	m.setStage(id, model.StageDownloading, "Downloading…", 0)
	// An update per percent is enough for the UI.
	lastPercent := -1
	return m.opts.Fetch.DownloadTo(ctx, url, path, func(p fetch.Progress) {
		percent := int(math.Floor(max(p.Progress, 0) * 100))
		if percent == lastPercent {
			return
		}
		lastPercent = percent
		m.update(id, func(j *model.DownloadJob) {
			j.Stage, j.Progress = model.StageDownloading, p.Progress
		})
	})
}

// unpack extracts the file at path if it is an archive or a .sng to be turned
// into a folder, and returns where the content is.
func (m *Manager) unpack(ctx context.Context, tmp string, job model.DownloadJob, path string, keepSNG bool, webPage string) (string, []string, error) {
	dir := filepath.Join(tmp, "_extracted")
	switch {
	case fetch.IsArchiveByMagic(path):
		m.setStage(job.ID, model.StageExtracting, "Extracting…", -1)
		skipped, err := fetch.Extract(ctx, m.opts.Config.Get().C3BinDir, path, dir)
		return dir, skipped, err
	case sng.IsSNG(path):
		if keepSNG {
			return tmp, nil, nil
		}
		m.setStage(job.ID, model.StageExtracting, "Unpacking .sng…", -1)
		_, err := sng.Extract(ctx, path, dir, job.Song.Artist+" - "+job.Song.Title)
		return dir, nil, err
	case fetch.IsHTMLFile(path):
		return "", nil, errors.New(webPage)
	}
	return tmp, nil, nil
}

// conSuffix ends the name of a package without an extension, as is usual for
// Rock Band customs.
func conSuffix(song model.SongResult) string {
	if song.GameFormat != nil && strings.HasPrefix(songid.ToLower(*song.GameFormat), "rb2") {
		return "_rb2con"
	}
	return "_rb3con"
}

func (m *Manager) saveOriginal(ctx context.Context, job model.DownloadJob, path, serverName string) (result, error) {
	if err := ctx.Err(); err != nil {
		return result{}, err
	}
	m.setStage(job.ID, model.StageInstalling, "Saving original file…", -1)
	ext := fetch.ArchiveExt(path)
	if ext == "" && fetch.IsConFile(path) {
		ext = conSuffix(job.Song)
	}
	installed, err := m.opts.Library.InstallOriginal(path, serverName, ext, job.Song, job.TargetSubfolder)
	if err != nil {
		return result{}, err
	}
	return result{"Done (original file)", first(installed)}, nil
}

func (m *Manager) saveOriginals(job model.DownloadJob, cons []string) (result, error) {
	m.setStage(job.ID, model.StageInstalling, "Saving original file…", -1)
	var saved []string
	for _, con := range cons {
		// Several packages keep their own names to stay apart.
		name := ""
		if len(cons) > 1 {
			name = filepath.Base(con)
		}
		installed, err := m.opts.Library.InstallOriginal(con, name, conSuffix(job.Song), job.Song, job.TargetSubfolder)
		if err != nil {
			return result{}, err
		}
		saved = append(saved, installed...)
	}
	return result{fmt.Sprintf("Done (%d original %s)", len(saved), plural(len(saved), "file")), first(saved)}, nil
}

// convert turns the Rock Band packages of workDir, or else its DTXMania songs,
// into Clone Hero folders. It returns what to install.
func (m *Manager) convert(ctx context.Context, tmp, id, workDir string, cons []string) (string, error) {
	inputs, convertOne := cons, m.opts.Converter.ConvertCon
	message := "Converting Rock Band audio — this can take a few minutes…"
	if len(inputs) == 0 {
		var err error
		if inputs, err = fetch.FindDTXEntries(ctx, workDir); err != nil || len(inputs) == 0 {
			return workDir, err
		}
		convertOne = m.opts.Converter.ConvertDTX
		message = "Converting DTXMania song — this can take a few minutes…"
	}

	m.setStage(id, model.StageConverting, message, -1)
	out := filepath.Join(tmp, "_converted")
	if err := os.MkdirAll(out, 0o777); err != nil {
		return "", fmt.Errorf("create conversion folder: %w", err)
	}
	for done, input := range inputs {
		err := convertOne(ctx, input, filepath.Join(out, fmt.Sprintf("song_%d", done)), func(p fetch.ConvertProgress) {
			overall := (float64(done) + max(p.Progress, 0)) / float64(len(inputs))
			m.setStage(id, model.StageConverting, p.Message, overall)
		})
		if err != nil {
			return "", err
		}
	}
	return out, nil
}

// videoRe matches the background videos Clone Hero can play.
var videoRe = regexp.MustCompile(`\.(?:` + strings.Join([]string{
	songid.FoldASCII("mp4"), songid.FoldASCII("webm"), songid.FoldASCII("avi"), songid.FoldASCII("mkv"),
	songid.FoldASCII("mov"), songid.FoldASCII("m4v"), songid.FoldASCII("ogv"), songid.FoldASCII("vp8"),
}, "|") + `)$`)

// removeVideos deletes the background videos below dir, packs included.
func removeVideos(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			slog.Warn("looking for background videos", "path", path, "error", err)
			return nil
		}
		if d.IsDir() || !videoRe.MatchString(d.Name()) {
			return nil
		}
		return os.Remove(path)
	})
}
