package update

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/framework/errorreport"
	"golang.org/x/sync/singleflight"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// StartDelay keeps the check at launch out of the way of the first paint.
const StartDelay = 4 * time.Second

const manualOnly = "Auto-update is not available on macOS builds — open the release page to download manually."

// Updater replaces the app with a newer version. MyGoUpdater is the real one.
type Updater interface {
	// Enabled reports whether this installation can update itself.
	Enabled() bool
	// Check returns the newer version, or nil when there is none.
	Check(context.Context) (*Available, error)
	// Restart starts the installed version.
	Restart()
}

// Available is a version that can be installed.
type Available struct {
	Version string
	// Install downloads the version and puts it in place of the app, which
	// runs on unchanged until it is restarted or next launched.
	Install func(ctx context.Context, progress func(downloaded, total int64)) error
}

type mygoUpdater struct{}

// MyGoUpdater updates the app through mygo.Updater.
func MyGoUpdater() Updater { return mygoUpdater{} }

func (mygoUpdater) Enabled() bool { return mygo.Updater.Enabled() }

func (mygoUpdater) Check(ctx context.Context) (*Available, error) {
	found, err := mygo.Updater.Check(ctx)
	if err != nil || found == nil {
		return nil, err
	}
	return &Available{Version: found.Version, Install: found.Install}, nil
}

func (mygoUpdater) Restart() { mygo.App.Relaunch() }

// Events tells the page how an update goes.
type Events struct {
	Available  func(model.UpdateAvailable)
	Progress   func(model.UpdateProgress)
	Downloaded func(model.UpdateDownloaded)
}

var (
	availableEvent  = mygo.NewEvent[model.UpdateAvailable]("update:available")
	progressEvent   = mygo.NewEvent[model.UpdateProgress]("update:progress")
	downloadedEvent = mygo.NewEvent[model.UpdateDownloaded]("update:downloaded")
)

// PageEvents sends the events to the app's windows.
func PageEvents() Events {
	send := func(name string, err error) {
		if err != nil {
			slog.Warn("send update event", "event", name, "error", err)
		}
	}
	return Events{
		Available:  func(e model.UpdateAvailable) { send(availableEvent.Name(), availableEvent.Broadcast(e)) },
		Progress:   func(e model.UpdateProgress) { send(progressEvent.Name(), progressEvent.Broadcast(e)) },
		Downloaded: func(e model.UpdateDownloaded) { send(downloadedEvent.Name(), downloadedEvent.Broadcast(e)) },
	}
}

// Service offers newer versions: installed by the app where it can, and
// otherwise as a link to the release. It is safe for concurrent use.
type Service struct {
	releases *Releases
	updater  Updater
	goos     string
	events   Events

	downloads singleflight.Group
	// fallback offers the release page once after the updater first fails.
	fallback sync.Once

	mu    sync.Mutex
	found *Available
	// installed is the version put in place of the app, if any.
	installed string
}

// NewService is for the platform goos.
func NewService(releases *Releases, updater Updater, goos string, events Events) *Service {
	return &Service{releases: releases, updater: updater, goos: goos, events: events}
}

// selfUpdating reports whether the app installs updates itself. The macOS
// builds are unsigned, so they do not.
func (s *Service) selfUpdating() bool {
	return s.goos != "darwin" && s.updater.Enabled()
}

// CheckAfter looks for a newer version once delay has passed, if enabled then
// says so.
func (s *Service) CheckAfter(delay time.Duration, enabled func() bool) {
	time.AfterFunc(delay, func() {
		defer errorreport.RecoverAndRepanicWithTags("update.check", "update")
		if !enabled() {
			return
		}
		ctx := context.Background()
		if !s.selfUpdating() {
			s.offerRelease(ctx)
			return
		}
		if _, err := s.check(ctx); err != nil {
			slog.Warn("check for updates", "error", err)
			s.fallback.Do(func() { s.offerRelease(ctx) })
		}
	})
}

// check asks the updater and offers what it finds.
func (s *Service) check(ctx context.Context) (*Available, error) {
	found, err := s.updater.Check(ctx)
	if err != nil || found == nil {
		return nil, err
	}
	s.mu.Lock()
	s.found = found
	s.mu.Unlock()
	s.events.Available(model.UpdateAvailable{Version: found.Version, CanAutoUpdate: true})
	return found, nil
}

// offerRelease offers the latest release's page if it is newer.
func (s *Service) offerRelease(ctx context.Context) *model.UpdateInfo {
	info := s.releases.Latest(ctx)
	if info != nil && info.HasUpdate {
		s.events.Available(model.UpdateAvailable{Version: info.Latest, URL: info.URL})
	}
	return info
}

// CheckNow looks for a newer version on the user's request.
func (s *Service) CheckNow(ctx context.Context) model.UpdateCheckResult {
	if s.selfUpdating() {
		found, err := s.check(ctx)
		switch {
		case err != nil:
			slog.Warn("check for updates", "error", err)
		case found == nil:
			return model.UpdateCheckResult{Status: model.UpdateStatusUpToDate, Version: s.releases.version}
		default:
			return model.UpdateCheckResult{Status: model.UpdateStatusAvailable, Version: found.Version, CanAutoUpdate: new(true)}
		}
	}
	info := s.offerRelease(ctx)
	switch {
	case info == nil:
		return model.UpdateCheckResult{Status: model.UpdateStatusError}
	case !info.HasUpdate:
		return model.UpdateCheckResult{Status: model.UpdateStatusUpToDate, Version: info.Current}
	}
	return model.UpdateCheckResult{Status: model.UpdateStatusAvailable, Version: info.Latest, CanAutoUpdate: new(false), URL: info.URL}
}

// Download installs the version last found. It returns when that is done.
func (s *Service) Download(ctx context.Context) model.UpdateDownloadResult {
	if s.goos == "darwin" {
		return model.UpdateDownloadResult{Error: manualOnly}
	}
	s.mu.Lock()
	found, installed := s.found, s.installed
	s.mu.Unlock()
	if found == nil {
		return model.UpdateDownloadResult{Error: "Please check update first"}
	}
	// Installing it again would keep it as the version to roll back to.
	if found.Version == installed {
		s.events.Downloaded(model.UpdateDownloaded{Version: found.Version})
		return model.UpdateDownloadResult{OK: true}
	}
	// A download outlives the page that asked for it.
	ctx = context.WithoutCancel(ctx)
	_, err, _ := s.downloads.Do(found.Version, func() (any, error) {
		return nil, s.install(ctx, found)
	})
	if err != nil {
		slog.Error("install update", "version", found.Version, "error", err)
		s.fallback.Do(func() { s.offerRelease(ctx) })
		return model.UpdateDownloadResult{Error: err.Error()}
	}
	return model.UpdateDownloadResult{OK: true}
}

func (s *Service) install(ctx context.Context, found *Available) error {
	sent := -1.0
	err := found.Install(ctx, func(downloaded, total int64) {
		if total <= 0 {
			return
		}
		percent := min(math.Round(float64(downloaded)/float64(total)*100), 100)
		if percent != sent {
			sent = percent
			s.events.Progress(model.UpdateProgress{Percent: percent})
		}
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.installed = found.Version
	s.mu.Unlock()
	s.events.Downloaded(model.UpdateDownloaded{Version: found.Version})
	return nil
}

// Restart switches to the downloaded version. Without it, that version starts
// at the next launch.
func (s *Service) Restart() {
	s.mu.Lock()
	installed := s.installed
	s.mu.Unlock()
	if installed != "" {
		s.updater.Restart()
	}
}
