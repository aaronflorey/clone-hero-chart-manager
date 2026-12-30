package main

import (
	"context"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/games"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/jobs"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sng"
)

// Jobs is the download and install queue.
type Jobs struct {
	jobs *jobs.Manager
}

// Enqueue queues the download of a song.
func (j *Jobs) Enqueue(song model.SongResult, subfolder string, opts model.EnqueueOptions) string {
	return j.jobs.Enqueue(song, subfolder, opts)
}

// EnqueueLocal queues a file or folder of the user's disk.
func (j *Jobs) EnqueueLocal(path string, song model.SongResult, subfolder string) string {
	return j.jobs.EnqueueLocal(path, song, subfolder)
}

// EnqueueLocalBatch queues dropped files and folders.
func (j *Jobs) EnqueueLocalBatch(paths []string, subfolder string) []string {
	return j.jobs.EnqueueLocalBatch(paths, subfolder)
}

// PeekFileMeta returns the artist and title of a local file, or null.
func (j *Jobs) PeekFileMeta(path string) *model.FileMeta { return sng.PeekFileMeta(path) }

// All returns the jobs, oldest first.
func (j *Jobs) All() []model.DownloadJob { return j.jobs.All() }

// ClearFinished forgets finished jobs.
func (j *Jobs) ClearFinished() { j.jobs.ClearFinished() }

// Cancel cancels a job.
func (j *Jobs) Cancel(id string) { j.jobs.Cancel(id) }

// CancelAll cancels every unfinished job.
func (j *Jobs) CancelAll() { j.jobs.CancelAll() }

// Game finds and starts Clone Hero and YARG.
type Game struct {
	games *games.Games
}

// Running returns the running game, or null.
func (g *Game) Running(ctx context.Context) *model.Game { return g.games.Running(ctx) }

// BringToFront focuses the running game, or starts the preferred one.
func (g *Game) BringToFront(ctx context.Context, prefer model.Game) model.BringToFrontResult {
	return g.games.BringToFront(ctx, prefer)
}

// CHExeStatus tells where Clone Hero is.
func (g *Game) CHExeStatus() model.ExeStatus { return g.games.CHExeStatus() }

// YARGExeStatus tells where YARG is.
func (g *Game) YARGExeStatus() model.ExeStatus { return g.games.YARGExeStatus() }

// Redetect looks for a game again, or returns null.
func (g *Game) Redetect(game model.Game) *string { return g.games.Redetect(game) }
