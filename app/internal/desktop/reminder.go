package desktop

import (
	_ "embed"
	"html"
	"runtime"
	"strings"

	"github.com/auron-labs/mygo"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// The window is larger than the pill in it, which leaves room for the shadow.
const (
	reminderWidth  = 260
	reminderHeight = 60
	reminderMargin = 30
)

//go:embed reminder.html
var reminderPage string

func reminderBounds(position model.ReminderPosition, work mygo.Rectangle) mygo.Rectangle {
	bounds := mygo.Rectangle{
		X:     work.X + work.Width - reminderWidth - reminderMargin,
		Y:     work.Y + work.Height - reminderHeight - reminderMargin,
		Width: reminderWidth, Height: reminderHeight,
	}
	if position == model.ReminderTopLeft || position == model.ReminderBottomLeft {
		bounds.X = work.X + reminderMargin
	}
	if position == model.ReminderTopLeft || position == model.ReminderTopRight {
		bounds.Y = work.Y + reminderMargin
	}
	return bounds
}

// formatHotkey writes an accelerator the way the platform names keys.
func formatHotkey(accelerator, goos string) string {
	if accelerator == "" {
		return "—"
	}
	names := map[string]string{"control": "Ctrl", "shift": "Shift", "alt": "Alt", "super": "Win", "meta": "Win"}
	separator := " + "
	if goos == "darwin" {
		names = map[string]string{
			"command": "⌘", "cmd": "⌘", "meta": "⌘", "super": "⌘",
			"control": "⌃", "ctrl": "⌃", "alt": "⌥", "option": "⌥", "shift": "⇧",
		}
		separator = "+"
	}
	keys := strings.Split(accelerator, "+")
	for i, key := range keys {
		keys[i] = strings.TrimSpace(key)
		if name, ok := names[strings.ToLower(keys[i])]; ok {
			keys[i] = name
		}
	}
	return strings.Join(keys, separator)
}

// showReminder shows the pill naming the shortcut that brings the window back.
// It stays until hidden and never takes the focus from the game.
func (d *Desktop) showReminder() {
	cfg := d.config.Get()
	if !cfg.ShowReminder {
		return
	}
	label := formatHotkey(cfg.Hotkeys.ToggleOverlay, runtime.GOOS)
	page := strings.Replace(reminderPage, "{{hotkey}}", html.EscapeString(label), 1)
	mygo.RunOnMain(func() {
		bounds := reminderBounds(cfg.ReminderPosition, mygo.Screen.PrimaryDisplay().WorkArea)
		if d.reminder == nil {
			d.reminder = mygo.NewWindow(mygo.WindowOptions{
				Width: bounds.Width, Height: bounds.Height,
				Position:  &mygo.Point{X: bounds.X, Y: bounds.Y},
				Hidden:    true,
				Frameless: true, Transparent: true, AlwaysOnTop: true, SkipTaskbar: true,
				DisableResize: true, DisableMove: true, DisableFocus: true, DisableShadow: true,
				IgnoreMouseEvents: true,
				// The page may not call into the app.
				Page: mygo.PageOptions{Untrusted: true},
			})
			d.reminder.OnClosed(func() { d.reminder = nil })
		}
		d.reminder.SetBounds(bounds)
		d.reminder.Page().LoadHTML(page, "")
		d.reminder.ShowInactive()
	})
}

// hideReminder and destroyReminder run on the main thread.
func (d *Desktop) hideReminder() {
	if d.reminder != nil {
		d.reminder.Hide()
	}
}

func (d *Desktop) destroyReminder() {
	if d.reminder != nil {
		d.reminder.Destroy()
		d.reminder = nil
	}
}
