// Command app is Chart Studio.
package main

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/framework/logging"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/audio"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/catalog"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chartlevels"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/desktop"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/editorui"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/fetch"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/games"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/jobs"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/library"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/setlist"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sources"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/update"
)

//go:embed build/icon.png
var icon []byte

const (
	// dataDirName is the folder of the user's config.json and catalog.db under
	// the per-user configuration directory. Clone Hero Chart Manager uses the
	// same one, so its settings and catalog carry over.
	dataDirName = "chm"
	seedName    = "catalog-seed.db.gz"
	// shutdownTimeout bounds how long quitting waits for running work.
	shutdownTimeout = 5 * time.Second
)

var (
	jobUpdateEvent     = mygo.NewEvent[model.DownloadJob]("jobs:update")
	catalogStatusEvent = mygo.NewEvent[model.CatalogStatus]("catalog:status")
	gameStatusEvent    = mygo.NewEvent[*model.Game]("game:status")
)

func main() {
	if err := errorreport.Init(mygo.App.Version()); err != nil {
		log.Print(err)
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	defer errorreport.Flush()
	defer errorreport.RecoverAndRepanic()
	// `mygo generate` only needs the types of the bound services, and nothing
	// may be written or started while it runs.
	if os.Getenv("MYGO_GENERATE") != "" {
		bindServices(&backend{})
		return mygo.App.Run()
	}
	// A second instance would write the same files; the running one takes over.
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	dataDir, logDir, err := useDataDir()
	if err != nil {
		errorreport.Capture(err, "app.data_dir", "main")
		return err
	}
	appLog, err := logging.Open(logOptions(logDir))
	if err != nil {
		errorreport.Capture(err, "logging.open", "main")
		return fmt.Errorf("open log: %w", err)
	}
	defer appLog.Close()
	slog.SetDefault(appLog.Logger)

	mygo.Intercept(reportCallPanics)

	app, err := newBackend(dataDir)
	if err != nil {
		errorreport.Capture(err, "app.start", "main")
		return err
	}
	bindServices(app)

	mygo.App.OnSecondInstance(func([]string, string) { app.desktop.Reveal() })
	mygo.App.WhenReady(app.start)
	mygo.App.OnQuit(app.shutdown)
	if runtime.GOOS == "darwin" {
		// macOS apps outlive their windows; the Dock icon opens one again.
		mygo.App.OnWindowAllClosed(func() {})
		mygo.App.OnActivate(func(bool) { app.desktop.Open() })
	}

	if err := mygo.App.Run(); err != nil {
		errorreport.Capture(err, "app.run", "main")
		return fmt.Errorf("run application: %w", err)
	}
	return nil
}

// backend holds what the bound services call into.
type backend struct {
	// ctx ends when the app quits.
	ctx    context.Context
	cancel context.CancelFunc
	// running counts the background work that shutdown waits for.
	running sync.WaitGroup

	dataDir, seedPath string

	config     *config.Store
	setlists   *setlist.Store
	levels     *chartlevels.Cache
	catalog    *catalog.Catalog
	syncer     *catalog.Syncer
	audio      *audio.Service
	library    *library.Library
	downloader *fetch.Downloader
	jobs       *jobs.Manager
	enchor     *sources.Enchor
	rv         *sources.RhythmVerse
	spotify    *sources.Spotify
	previewer  *sources.Previewer
	games      *games.Games
	roots      *roots.Roots
	editors    *editorui.Editors
	desktop    *desktop.Desktop
	releases   *update.Releases
	updates    *update.Service
}

// newBackend builds the app's parts. Nothing here reads the library or waits for
// the disk: that is left to start and to the first call that needs it.
func newBackend(dataDir string) (*backend, error) {
	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return nil, fmt.Errorf("find the resources directory: %w", err)
	}
	documents, err := mygo.App.Path(mygo.PathDocuments)
	if err != nil {
		return nil, fmt.Errorf("find the documents directory: %w", err)
	}
	b := &backend{dataDir: dataDir, seedPath: filepath.Join(resources, seedName)}
	if mygo.IsDev() {
		b.seedPath = filepath.Join("build", seedName)
	}
	b.ctx, b.cancel = context.WithCancel(context.Background())

	b.config = config.New(dataDir, config.SearchRoots(resources))
	libraryRoots := roots.New(b.config)
	b.roots, b.editors = libraryRoots, editorui.New()
	b.setlists = setlist.New(documents, dataDir, func() string { return b.config.Get().SongsDir })
	b.levels = chartlevels.NewCache(dataDir)

	b.catalog = catalog.New(filepath.Join(dataDir, "catalog.db"))
	b.enchor = sources.NewEnchor("", "")
	b.rv = sources.NewRhythmVerse("")
	b.syncer = catalog.NewSyncer(b.ctx, b.catalog,
		catalog.PageSource{Fetch: b.enchor.CatalogPage, PerPage: sources.EnchorCatalogPerPage},
		catalog.PageSource{Fetch: b.rv.CatalogPage, PerPage: sources.RVCatalogRecords},
		func(status model.CatalogStatus) { broadcast(catalogStatusEvent, status) })
	b.spotify = sources.NewSpotify("", "")
	b.previewer = sources.NewPreviewer(mygo.App.Version(), "", "")

	b.audio, err = audio.New(audio.Options{
		Config: b.config,
		Roots:  libraryRoots,
		Cache:  loudnessCache{ctx: b.ctx, catalog: b.catalog},
		// The macOS web view cannot play Ogg.
		OggAsWAV: runtime.GOOS == "darwin",
	})
	if err != nil {
		b.cancel()
		return nil, err
	}
	b.library = library.New(library.Deps{
		Config:     b.config,
		Roots:      libraryRoots,
		Setlists:   b.setlists,
		Levels:     b.levels,
		Trash:      mygo.Shell.TrashItem,
		OpenPath:   mygo.Shell.OpenPath,
		Reveal:     mygo.Shell.ShowItemInFolder,
		CloseAudio: b.audio.CloseUnder,
	})
	b.downloader = fetch.NewDownloader(nil)
	b.jobs = jobs.New(b.ctx, jobs.Options{
		Config:    b.config,
		Fetch:     b.downloader,
		Converter: fetch.NewConverter(b.config, b.downloader, filepath.Join(dataDir, "onyx")),
		Library:   b.library,
		OnUpdate:  func(job model.DownloadJob) { broadcast(jobUpdateEvent, job) },
	})

	b.games = games.New(b.config, dataDir)
	b.desktop = desktop.New(b.config, b.games, icon)
	b.releases = update.NewReleases(mygo.App.Version(), dataDir, &http.Client{Timeout: 5 * time.Minute})
	b.updates = update.NewService(b.releases, update.MyGoUpdater(), runtime.GOOS, update.PageEvents())
	return b, nil
}

// start runs once the app is ready, on the main thread.
func (b *backend) start() {
	b.running.Go(func() {
		defer errorreport.RecoverAndRepanicWithTags("app.start", "desktop")
		// Detecting the game and tools walks the disk, and the window needs
		// the settings.
		b.config.Load()
		if b.ctx.Err() != nil {
			return
		}
		mygo.RunOnMain(b.desktop.Start)
		games.Poller{Running: b.games.Running, OnChange: b.gameChanged}.Run(b.ctx)
	})
	b.running.Go(func() {
		defer errorreport.RecoverAndRepanicWithTags("app.start", "catalog")
		if err := b.catalog.Open(b.ctx, b.seedPath); err != nil {
			// The app works on the live APIs without it.
			slog.Error("open catalog", "seed", b.seedPath, "error", err)
			return
		}
		// The page may have asked before the catalog was open.
		broadcast(catalogStatusEvent, b.syncer.Status())
		b.syncer.Start()
	})
	b.updates.CheckAfter(update.StartDelay, func() bool { return b.config.Get().AutoCheckUpdates })
	// Read ahead, so that the settings show them at once.
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("release_notes.read", "update")
		b.releases.CurrentNotes(b.ctx)
	}()
}

func (b *backend) gameChanged(running, previous *model.Game) {
	broadcast(gameStatusEvent, running)
	b.desktop.GameChanged(running, previous)
}

// shutdown runs on the main thread after the event loop has stopped.
func (b *backend) shutdown() {
	b.cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.jobs.Close()
		b.running.Wait()
		b.syncer.Stop()
		if err := b.catalog.Close(); err != nil {
			slog.Error("close catalog", "error", err)
		}
		if err := b.audio.Close(); err != nil {
			slog.Error("close audio server", "error", err)
		}
		b.setlists.Flush()
		b.levels.Flush()
	}()
	select {
	case <-done:
	case <-time.After(shutdownTimeout):
		slog.Warn("quitting before background work finished", "timeout", shutdownTimeout)
	}
	b.desktop.Close()
	// The system may end the process as soon as this returns.
	errorreport.Flush()
}

func broadcast[T any](event *mygo.Event[T], payload T) {
	if err := event.Broadcast(payload); err != nil {
		slog.Warn("send event", "event", event.Name(), "error", err)
	}
}

// loudnessCache keeps measured loudness in the catalog.
type loudnessCache struct {
	ctx     context.Context
	catalog *catalog.Catalog
}

func (c loudnessCache) Loudness(rel string) (model.Loudness, string, bool, error) {
	return c.catalog.Loudness(c.ctx, rel)
}

func (c loudnessCache) SetLoudness(rel string, loudness model.Loudness, signature string) error {
	return c.catalog.SetLoudness(c.ctx, rel, loudness, signature)
}

// useDataDir points the app's data and logs at dataDirName, whatever the app is
// named, and returns both directories.
func useDataDir() (dataDir, logDir string, err error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", "", fmt.Errorf("find the configuration directory: %w", err)
	}
	dataDir = filepath.Join(configDir, dataDirName)
	logDir = filepath.Join(dataDir, "logs")
	// MyGo creates neither: it leaves directories given to SetPath as they are.
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return "", "", fmt.Errorf("create the data directory: %w", err)
	}
	mygo.App.SetPath(mygo.PathUserData, dataDir)
	mygo.App.SetPath(mygo.PathLogs, logDir)
	return dataDir, logDir, nil
}

func logOptions(dir string) logging.Options {
	options := logging.DefaultOptions(mygo.IsDev(), dir)
	options.Version = mygo.App.Version()
	return options
}

// reportCallPanics reports a panic in a bound method, which MyGo would otherwise
// recover into a failed call that error reporting never sees.
func reportCallPanics(ctx context.Context, call mygo.CallInfo, next func(context.Context) (any, error)) (any, error) {
	defer errorreport.RecoverAndRepanicWithTags(call.Method, "ipc")
	return next(ctx)
}
