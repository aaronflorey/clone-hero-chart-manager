package main

import (
	"context"
	"log/slog"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/framework/errorreport"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/desktop"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/update"
)

// App controls the window and the application.
type App struct {
	dataDir string
	desktop *desktop.Desktop
}

// Version is the version of the app.
func (a *App) Version() string { return mygo.App.Version() }

// SentryDSN is where the page reports its errors, or empty.
func (a *App) SentryDSN() string { return errorreport.DSN() }

// Hide hides the window and returns to a running game.
func (a *App) Hide() { a.desktop.Hide() }

// ToggleMaximize maximizes the window or restores it.
func (a *App) ToggleMaximize() { a.desktop.ToggleMaximize() }

// IsMaximized reports whether the window is maximized.
func (a *App) IsMaximized() bool { return a.desktop.IsMaximized() }

// Quit quits the app.
func (a *App) Quit() { mygo.App.Quit() }

// PauseHotkeys releases the global shortcut while the user records one.
func (a *App) PauseHotkeys() { a.desktop.UnregisterHotkeys() }

// ResumeHotkeys binds the global shortcut again.
func (a *App) ResumeHotkeys() { a.desktop.RegisterHotkeys() }

// OpenExternal opens a web address in the browser.
func (a *App) OpenExternal(url string) { a.desktop.OpenExternal(url) }

// OpenDataFolder shows the app's data in the file manager.
func (a *App) OpenDataFolder() {
	if err := mygo.Shell.OpenPath(a.dataDir); err != nil {
		slog.Warn("open data folder", "path", a.dataDir, "error", err)
	}
}

// CacheSize is how many bytes the web view's cache takes on disk.
func (a *App) CacheSize() (int64, error) { return webCacheSize() }

// ClearCache deletes the web view's cache, keeping what the page has stored,
// and returns the size that is left.
func (a *App) ClearCache() (int64, error) {
	if err := mygo.DefaultSession().ClearData(mygo.SiteDataCaches); err != nil {
		return 0, err
	}
	return webCacheSize()
}

// Updates offers newer versions of the app and their release notes.
type Updates struct {
	releases *update.Releases
	updates  *update.Service
}

// Check looks for a newer version.
func (u *Updates) Check(ctx context.Context) model.UpdateCheckResult { return u.updates.CheckNow(ctx) }

// Download installs the version last found.
func (u *Updates) Download(ctx context.Context) model.UpdateDownloadResult {
	return u.updates.Download(ctx)
}

// Restart switches to the downloaded version.
func (u *Updates) Restart() { u.updates.Restart() }

// ReleaseNotesSince returns the releases newer than since, newest first. A null
// limit means the usual number.
func (u *Updates) ReleaseNotesSince(ctx context.Context, since string, limit *int) []model.ReleaseNotes {
	if limit == nil {
		limit = new(update.DefaultNotesSince)
	}
	return u.releases.NotesSince(ctx, since, *limit)
}

// ReleaseNotesMilestone returns the releases of the running minor version.
func (u *Updates) ReleaseNotesMilestone(ctx context.Context) []model.ReleaseNotes {
	return u.releases.NotesMilestone(ctx)
}

// ReleaseNotesCurrent returns the notes of the running version.
func (u *Updates) ReleaseNotesCurrent(ctx context.Context) *model.ReleaseNotes {
	return u.releases.CurrentNotes(ctx)
}
