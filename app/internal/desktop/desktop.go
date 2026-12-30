// Package desktop is the app's presence on the desktop: the main window, the
// reminder shown over a running game, the tray icon, the macOS menu and the
// global shortcut.
package desktop

import (
	"context"
	"log/slog"
	"regexp"
	"runtime"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/framework/errorreport"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// Games finds and focuses the running game. *games.Games implements it.
type Games interface {
	Running(context.Context) *model.Game
	BringToFront(context.Context, model.Game) model.BringToFrontResult
}

// Desktop is safe for concurrent use.
type Desktop struct {
	config *config.Store
	games  Games
	icon   []byte

	// The fields below belong to the main thread.
	window   *mygo.Window
	reminder *mygo.Window
	tray     *mygo.Tray
	scale    float64
	// normal is the bounds the window returns to from the maximized state.
	normal mygo.Rectangle
	// hiddenMaximized is set while a window that was hidden maximized.
	hiddenMaximized bool
	saveTimer       *time.Timer
	// blurred is when the window last lost the focus.
	blurred time.Time
}

// New shows icon, a PNG, in the tray.
func New(cfg *config.Store, games Games, icon []byte) *Desktop {
	return &Desktop{config: cfg, games: games, icon: icon}
}

// Start creates the window, the tray icon, the menu and the global shortcut.
// Call it once the app is ready.
func (d *Desktop) Start() {
	if runtime.GOOS == "darwin" {
		d.setMenu()
	}
	d.Open()
	d.createTray()
	d.RegisterHotkeys()
}

// Close removes what would outlive the windows.
func (d *Desktop) Close() {
	d.UnregisterHotkeys()
	mygo.RunOnMain(func() {
		if d.tray != nil {
			d.tray.Destroy()
			d.tray = nil
		}
		d.destroyReminder()
	})
}

// Window returns the main window, or nil while there is none.
func (d *Desktop) Window() (window *mygo.Window) {
	mygo.RunOnMain(func() { window = d.window })
	return window
}

// Reveal shows and focuses the main window.
func (d *Desktop) Reveal() {
	mygo.RunOnMain(func() {
		if d.window == nil {
			return
		}
		d.hideReminder()
		if d.window.IsMinimized() {
			d.window.Restore()
		}
		d.window.Show()
		// X11 forgets that a hidden window was maximized.
		if d.hiddenMaximized && !d.window.IsMaximized() {
			d.window.SetBounds(d.normal)
			d.window.Maximize()
		}
		d.hiddenMaximized = false
		d.window.Focus()
	})
}

// Toggle hides the window if it has the focus and reveals it otherwise. It may
// take seconds, so event listeners call it on a goroutine.
func (d *Desktop) Toggle() { d.toggle(false) }

// toggle takes hadFocus from a caller that knows better than the window does.
func (d *Desktop) toggle(hadFocus bool) {
	defer errorreport.RecoverAndRepanicWithTags("window.toggle", "desktop")
	hidden := false
	mygo.RunOnMain(func() {
		if d.window == nil {
			return
		}
		if d.window.IsVisible() && (hadFocus || d.window.IsFocused()) {
			d.hide()
			hidden = true
			return
		}
		d.Reveal()
	})
	if hidden {
		d.returnToGame()
	}
}

// Hide hides the window and gives the focus back to a running game. It may
// take seconds.
func (d *Desktop) Hide() {
	hidden := false
	mygo.RunOnMain(func() {
		if d.window != nil {
			d.hide()
			hidden = true
		}
	})
	if hidden {
		d.returnToGame()
	}
}

// hide saves the geometry first: a hidden window may no longer report it.
// Main thread only.
func (d *Desktop) hide() {
	if !d.window.IsVisible() {
		return
	}
	d.save(d.windowState())
	d.hiddenMaximized = d.window.IsMaximized()
	d.window.Hide()
}

// returnToGame is needed because hiding a window does not activate the one the
// user came from.
func (d *Desktop) returnToGame() {
	ctx := context.Background()
	game := d.games.Running(ctx)
	if game == nil {
		return
	}
	if result := d.games.BringToFront(ctx, *game); !result.OK {
		slog.Warn("return to game", "game", *game, "error", result.Error)
	}
	d.showReminder()
}

// GameChanged shows the reminder when a game starts behind the window and
// hides it when no game runs any more. It matches games.Poller.OnChange.
func (d *Desktop) GameChanged(running, previous *model.Game) {
	switch {
	case running != nil && previous == nil:
		front := false
		mygo.RunOnMain(func() { front = d.window != nil && d.window.IsVisible() && d.window.IsFocused() })
		if !front {
			d.showReminder()
		}
	case running == nil && previous != nil:
		mygo.RunOnMain(d.hideReminder)
	}
}

// ToggleMaximize maximizes the window or restores it.
func (d *Desktop) ToggleMaximize() {
	mygo.RunOnMain(func() {
		if d.window != nil {
			d.window.ToggleMaximize()
		}
	})
}

// IsMaximized reports whether the window is maximized.
func (d *Desktop) IsMaximized() (maximized bool) {
	mygo.RunOnMain(func() { maximized = d.window != nil && d.window.IsMaximized() })
	return maximized
}

var webURL = regexp.MustCompile(`(?i)^https?://`)

// OpenExternal opens a web address in the browser. Other schemes are ignored:
// addresses come from remote catalogs and must not start local handlers.
func (d *Desktop) OpenExternal(url string) {
	if !webURL.MatchString(url) {
		return
	}
	if err := mygo.Shell.OpenExternal(url); err != nil {
		slog.Warn("open in browser", "url", url, "error", err)
	}
}
