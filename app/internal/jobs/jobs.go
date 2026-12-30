// Package jobs runs the download queue: each song is downloaded, unpacked,
// converted if needed and installed into the library.
package jobs

import (
	"context"
	"log/slog"
	"slices"
	"sync"

	"github.com/google/uuid"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/fetch"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// Installer puts finished songs into the library. *library.Library is one.
type Installer interface {
	Install(sourceRoot string, song model.SongResult, subfolder string) ([]string, error)
	InstallOriginal(filePath, serverName, ext string, song model.SongResult, subfolder string) ([]string, error)
}

// Options are what a Manager works with. All fields are required.
type Options struct {
	Config    *config.Store
	Fetch     *fetch.Downloader
	Converter *fetch.Converter
	Library   Installer
	// OnUpdate gets a snapshot of a job whenever it changes, one call at a time
	// and in the order of the changes. It must not call Close.
	OnUpdate func(model.DownloadJob)
}

// Manager is the download queue. It is safe for concurrent use.
type Manager struct {
	opts Options
	ctx  context.Context
	stop context.CancelFunc

	mu   sync.Mutex
	jobs map[string]*entry
	// order lists the IDs in jobs, oldest first.
	order  []string
	queue  []string
	active int
	closed bool

	// Snapshots wait in outbox for the delivery goroutine, so that OnUpdate runs
	// without mu held and may call back into the Manager.
	outbox    []model.DownloadJob
	changed   *sync.Cond
	drained   bool
	delivered chan struct{}

	running sync.WaitGroup
}

type entry struct {
	job model.DownloadJob
	// cancel aborts the job while it runs; nil before that.
	cancel context.CancelFunc
}

// New returns an empty queue. Canceling ctx cancels its jobs; Close still has
// to be called.
func New(ctx context.Context, opts Options) *Manager {
	ctx, stop := context.WithCancel(ctx)
	m := &Manager{opts: opts, ctx: ctx, stop: stop, jobs: map[string]*entry{}, delivered: make(chan struct{})}
	m.changed = sync.NewCond(&m.mu)
	go m.deliver()
	return m
}

// Enqueue queues the download of a song into subfolder of the library (empty
// for its root) and returns the job ID.
func (m *Manager) Enqueue(song model.SongResult, subfolder string, opts model.EnqueueOptions) string {
	format := opts.RBFormat
	if format == "" {
		format = m.opts.Config.Get().RBFormat
	}
	return m.add(model.DownloadJob{
		Song:            cloneSong(song),
		TargetSubfolder: subfolder,
		KeepOriginal:    !opts.Convert && format == model.RBOriginal,
	})
}

// All returns the jobs, oldest first.
func (m *Manager) All() []model.DownloadJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := make([]model.DownloadJob, 0, len(m.order))
	for _, id := range m.order {
		all = append(all, snapshot(m.jobs[id].job))
	}
	return all
}

// ClearFinished forgets the jobs that are done, failed or canceled.
func (m *Manager) ClearFinished() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.order = slices.DeleteFunc(m.order, func(id string) bool {
		if !finished(m.jobs[id].job.Stage) {
			return false
		}
		delete(m.jobs, id)
		return true
	})
}

// Cancel cancels a job. A queued one never starts. A running one is aborted,
// unless it is already installing: the library gets whole songs or nothing.
func (m *Manager) Cancel(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelLocked(id)
}

// CancelAll cancels every unfinished job.
func (m *Manager) CancelAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelAllLocked()
}

// Close cancels all jobs, waits until they have removed their temporary files
// and until the last update is delivered.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.cancelAllLocked()
	m.mu.Unlock()
	m.stop()
	m.running.Wait()

	m.mu.Lock()
	m.drained = true
	m.changed.Signal()
	m.mu.Unlock()
	<-m.delivered
}

func (m *Manager) add(job model.DownloadJob) string {
	job.ID = uuid.NewString()
	job.Stage = model.StageQueued
	job.Progress = -1

	m.mu.Lock()
	defer m.mu.Unlock()
	m.jobs[job.ID] = &entry{job: job}
	m.order = append(m.order, job.ID)
	m.queue = append(m.queue, job.ID)
	m.publishLocked(job)
	m.pumpLocked()
	return job.ID
}

func finished(stage model.JobStage) bool {
	return stage == model.StageDone || stage == model.StageError || stage == model.StageCanceled
}

func (m *Manager) cancelAllLocked() {
	for _, id := range m.order {
		m.cancelLocked(id)
	}
}

func (m *Manager) cancelLocked(id string) {
	e := m.jobs[id]
	if e == nil || finished(e.job.Stage) {
		return
	}
	if i := slices.Index(m.queue, id); i >= 0 {
		m.queue = slices.Delete(m.queue, i, i+1)
		e.job.Stage, e.job.Message, e.job.Progress = model.StageCanceled, "Canceled", -1
		m.publishLocked(e.job)
		return
	}
	e.cancel()
}

// pumpLocked starts queued jobs while the setting allows more of them.
func (m *Manager) pumpLocked() {
	if m.closed {
		return
	}
	limit := min(4, max(1, m.opts.Config.Get().MaxConcurrentDownloads))
	for len(m.queue) > 0 && m.active < limit {
		e := m.jobs[m.queue[0]]
		m.queue = m.queue[1:]
		m.active++
		ctx, cancel := context.WithCancel(m.ctx)
		e.cancel = cancel
		job := snapshot(e.job)
		m.running.Go(func() {
			defer cancel()
			m.run(ctx, job)

			m.mu.Lock()
			defer m.mu.Unlock()
			m.active--
			m.pumpLocked()
		})
	}
}

// update changes a job and publishes it.
func (m *Manager) update(id string, change func(*model.DownloadJob)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.jobs[id]
	if e == nil {
		slog.Warn("update for a job that is gone", "job", id)
		return
	}
	change(&e.job)
	m.publishLocked(e.job)
}

func (m *Manager) setStage(id string, stage model.JobStage, message string, progress float64) {
	m.update(id, func(j *model.DownloadJob) {
		j.Stage, j.Message, j.Progress = stage, message, progress
	})
}

func (m *Manager) publishLocked(job model.DownloadJob) {
	m.outbox = append(m.outbox, snapshot(job))
	m.changed.Signal()
}

func (m *Manager) deliver() {
	defer close(m.delivered)
	for {
		m.mu.Lock()
		for len(m.outbox) == 0 && !m.drained {
			m.changed.Wait()
		}
		batch := m.outbox
		m.outbox = nil
		m.mu.Unlock()
		if len(batch) == 0 {
			return
		}
		for _, job := range batch {
			m.opts.OnUpdate(job)
		}
	}
}
