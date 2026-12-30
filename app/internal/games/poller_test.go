package games_test

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/games"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

func TestPollerReportsChangesUntilStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch, yarg := model.GameCloneHero, model.GameYARG
		results := []*model.Game{nil, nil, &ch, &ch, &yarg, nil}
		start := time.Now()
		var polled []time.Duration
		var changes []string
		name := func(g *model.Game) string {
			if g == nil {
				return "-"
			}
			return string(*g)
		}
		ctx, stop := context.WithCancel(t.Context())
		go games.Poller{
			Running: func(context.Context) *model.Game {
				polled = append(polled, time.Since(start))
				// A slow poll must not make the next ones pile up.
				if len(polled) == 2 {
					time.Sleep(7 * time.Second)
				}
				return results[min(len(polled), len(results))-1]
			},
			OnChange: func(running, previous *model.Game) {
				changes = append(changes, name(previous)+">"+name(running))
			},
		}.Run(ctx)

		time.Sleep(22 * time.Second)
		stop()
		synctest.Wait()
		polls := len(polled)
		time.Sleep(time.Minute)

		if want := []string{"->-", "->clone-hero", "clone-hero>yarg", "yarg>-"}; !slices.Equal(changes, want) {
			t.Errorf("changes = %q, want %q", changes, want)
		}
		ms := time.Millisecond
		// The tick that fell due during the slow poll runs once, right after it.
		want := []time.Duration{1200 * ms, 3000 * ms, 10000 * ms, 12000 * ms, 15000 * ms, 18000 * ms, 21000 * ms}
		if !slices.Equal(polled, want) {
			t.Errorf("polled at %v, want %v", polled, want)
		}
		if len(polled) != polls {
			t.Error("polled after being stopped")
		}
	})
}
