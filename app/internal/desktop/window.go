package desktop

import (
	"log/slog"
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/auron-labs/mygo"

	"github.com/xlzipx/clone-hero-chart-manager/app/internal/model"
)

// The sizes the page is designed for, in CSS pixels. At the default width all
// filter fields fit in one row.
const (
	designWidth     = 1660
	designHeight    = 1044
	designMinWidth  = 1100
	designMinHeight = 700
	maxUIScale      = 3

	saveDelay = 600 * time.Millisecond
)

var (
	activeEvent    = mygo.NewEvent[bool]("window:active")
	maximizedEvent = mygo.NewEvent[bool]("overlay:maximized")
)

func clampScale(scale float64) float64 {
	if !(scale > 0) || math.IsInf(scale, 1) {
		return 1
	}
	return min(scale, maxUIScale)
}

// scaled converts a design length to the window's units at a page zoom, no
// larger than limit.
func scaled(css int, scale float64, limit int) int {
	return min(int(math.Round(float64(css)*scale)), limit)
}

// placement returns the size of a new window and, when the saved one can still
// be reached, its position. primary and nearest are the work areas of the
// primary display and of the display matching saved.
func placement(saved *model.WindowState, primary, nearest mygo.Rectangle, scale float64) (bounds mygo.Rectangle, positioned bool) {
	bounds.Width = scaled(designWidth, scale, primary.Width)
	bounds.Height = scaled(designHeight, scale, primary.Height)
	if saved == nil || saved.Width <= 0 || saved.Height <= 0 {
		return bounds, false
	}
	overlapWidth := min(saved.X+saved.Width, nearest.X+nearest.Width) - max(saved.X, nearest.X)
	overlapHeight := min(saved.Y+saved.Height, nearest.Y+nearest.Height) - max(saved.Y, nearest.Y)
	// A window left on a display that is gone would open out of reach.
	if overlapWidth < 120 || overlapHeight < 60 {
		return bounds, false
	}
	bounds.Width = max(scaled(designMinWidth, scale, primary.Width), min(saved.Width, nearest.Width))
	bounds.Height = max(scaled(designMinHeight, scale, primary.Height), min(saved.Height, nearest.Height))
	bounds.X = min(max(saved.X, nearest.X), nearest.X+nearest.Width-bounds.Width)
	bounds.Y = min(max(saved.Y, nearest.Y), nearest.Y+nearest.Height-bounds.Height)
	return bounds, true
}

// Open creates the main window, unless there is one.
func (d *Desktop) Open() {
	mygo.RunOnMain(d.open)
}

func (d *Desktop) open() {
	if d.window != nil {
		return
	}
	cfg := d.config.Get()
	d.scale = clampScale(cfg.UIScale)
	saved := cfg.WindowState
	primary := mygo.Screen.PrimaryDisplay().WorkArea
	nearest := primary
	if saved != nil {
		nearest = mygo.Screen.DisplayMatching(mygo.Rectangle{X: saved.X, Y: saved.Y, Width: saved.Width, Height: saved.Height}).WorkArea
	}
	bounds, positioned := placement(saved, primary, nearest, d.scale)

	options := mygo.WindowOptions{
		Title:           "Clone Hero Chart Manager",
		URL:             "/",
		Width:           bounds.Width,
		Height:          bounds.Height,
		MinWidth:        scaled(designMinWidth, d.scale, primary.Width),
		MinHeight:       scaled(designMinHeight, d.scale, primary.Height),
		BackgroundColor: "#0e0e10", // --bg of the page
		Hidden:          true,
		Page: mygo.PageOptions{
			ZoomFactor: d.scale,
			// Previews start after the app has fetched the audio, too late to
			// count as a response to the click.
			Autoplay: mygo.AutoplayAllow,
			// The player goes on while the window is hidden.
			BackgroundThrottling: mygo.ThrottlingOff,
		},
	}
	if positioned {
		options.Position = &mygo.Point{X: bounds.X, Y: bounds.Y}
		options.Maximized = saved.Maximized
	}
	if runtime.GOOS == "windows" {
		// Keeps the native frame, and with it the shadow, rounded corners, Snap
		// and resizing edges, which a frameless window lacks on Windows.
		options.TitleBarStyle = mygo.TitleBarHidden
		options.HideWindowButtons = true
	} else {
		options.Frameless = true
	}
	window := mygo.NewWindow(options)
	d.window = window
	d.normal = bounds
	if !positioned {
		d.normal = window.Bounds()
	}
	d.watch(window)
}

// watch keeps the page and the saved geometry up to date with the window.
func (d *Desktop) watch(window *mygo.Window) {
	window.OnReadyToShow(window.Show)

	sendActive := func() {
		activeEvent.Emit(window, window.IsFocused() && window.IsVisible() && !window.IsMinimized())
	}
	for _, on := range []func(func()) func(){
		window.OnFocus, window.OnBlur, window.OnShow, window.OnHide, window.OnMinimize, window.OnRestore,
	} {
		on(sendActive)
	}

	window.OnBlur(func() { d.blurred = time.Now() })

	page := window.Page()
	// A reload keeps neither.
	page.OnDOMReady(func() {
		page.SetZoomFactor(d.scale)
		sendActive()
	})
	page.OnContextMenu(editMenu)

	window.OnResize(d.queueSave)
	window.OnMove(d.queueSave)
	window.OnMaximize(func() {
		maximizedEvent.Emit(window, true)
		d.queueSave()
	})
	window.OnUnmaximize(func() {
		maximizedEvent.Emit(window, false)
		d.queueSave()
	})
	window.OnClose(func(*mygo.CloseEvent) {
		if d.saveTimer != nil {
			d.saveTimer.Stop()
		}
		// Written here and now: the app may be quitting.
		d.save(d.windowState())
	})
	window.OnClosed(func() {
		d.window = nil
		// The hidden reminder would otherwise keep the app running.
		d.destroyReminder()
	})
}

// queueSave saves the geometry once it has stopped changing.
func (d *Desktop) queueSave() {
	if d.saveTimer != nil {
		d.saveTimer.Stop()
	}
	d.saveTimer = time.AfterFunc(saveDelay, func() {
		var state *model.WindowState
		mygo.RunOnMain(func() { state = d.windowState() })
		d.save(state)
	})
}

// windowState is the geometry to remember, or nil while there is none. A
// maximized window keeps the bounds it returns to, and one hidden maximized
// was saved as it hid. Main thread only.
func (d *Desktop) windowState() *model.WindowState {
	if d.window == nil || d.hiddenMaximized || d.window.IsMinimized() || d.window.IsFullScreen() {
		return nil
	}
	maximized := d.window.IsMaximized()
	if !maximized {
		d.normal = d.window.Bounds()
	}
	return &model.WindowState{X: d.normal.X, Y: d.normal.Y, Width: d.normal.Width, Height: d.normal.Height, Maximized: maximized}
}

func (d *Desktop) save(state *model.WindowState) {
	if state == nil {
		return
	}
	if _, err := d.config.Update(func(c *model.AppConfig) { c.WindowState = state }); err != nil {
		slog.Error("save window geometry", "error", err)
	}
}

// SetUIScale zooms the page and keeps the window large enough for its layout.
func (d *Desktop) SetUIScale(scale float64) {
	mygo.RunOnMain(func() {
		d.scale = clampScale(scale)
		if d.window == nil {
			return
		}
		d.window.Page().SetZoomFactor(d.scale)
		area := mygo.Screen.DisplayMatching(d.window.Bounds()).WorkArea
		// A window below the new minimum grows to it.
		d.window.SetMinimumSize(scaled(designMinWidth, d.scale, area.Width), scaled(designMinHeight, d.scale, area.Height))
	})
}

// editMenu reduces the web view's context menu to editing: cut, copy, paste
// and select all in fields, copy over selected text, and nothing elsewhere.
func editMenu(e *mygo.ContextMenuEvent) {
	// The web view's own item knows whether it applies; some lack one.
	item := func(id string, role mygo.MenuRole) *mygo.MenuItem {
		if own := e.Menu.ItemByID(id); own != nil {
			return own
		}
		return &mygo.MenuItem{Role: role}
	}
	switch {
	case e.Editable:
		e.Menu = mygo.NewMenu([]*mygo.MenuItem{
			item(mygo.ContextMenuCut, mygo.RoleCut),
			item(mygo.ContextMenuCopy, mygo.RoleCopy),
			item(mygo.ContextMenuPaste, mygo.RolePaste),
			mygo.Separator(),
			item(mygo.ContextMenuSelectAll, mygo.RoleSelectAll),
		})
	case strings.TrimSpace(e.SelectionText) != "":
		e.Menu = mygo.NewMenu([]*mygo.MenuItem{item(mygo.ContextMenuCopy, mygo.RoleCopy)})
	default:
		e.PreventDefault()
	}
}
