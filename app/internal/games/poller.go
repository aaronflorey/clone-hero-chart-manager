package games

import (
	"context"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

const (
	// The first poll waits so that it does not compete with the window coming up.
	firstPoll    = 1200 * time.Millisecond
	pollInterval = 3 * time.Second
)

// Poller watches which game is running.
type Poller struct {
	// Running is usually Games.Running.
	Running func(context.Context) *model.Game
	// OnChange gets the first result and every later change; previous is nil
	// for the first one. It is called from Run's goroutine.
	OnChange func(running, previous *model.Game)
}

// Run polls until ctx is done. Polls never overlap.
func (p Poller) Run(ctx context.Context) {
	start := time.NewTimer(firstPoll)
	defer start.Stop()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	var previous *model.Game
	reported := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-start.C:
		case <-ticker.C:
		}
		running := p.Running(ctx)
		if ctx.Err() != nil {
			return
		}
		if reported && sameGame(running, previous) {
			continue
		}
		p.OnChange(running, previous)
		previous, reported = running, true
	}
}

func sameGame(a, b *model.Game) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
