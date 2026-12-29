package desktop

import (
	"log/slog"

	"github.com/auron-labs/mygo"
)

func (d *Desktop) createTray() {
	toggle := func() { go d.Toggle() }
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ToolTip: "CH - PickUp Chart",
		Menu: mygo.NewMenu([]*mygo.MenuItem{
			{Label: "Show / hide window", Click: func(*mygo.MenuItem, *mygo.Window) { toggle() }},
			{Label: "Show window", Click: func(*mygo.MenuItem, *mygo.Window) { d.Reveal() }},
			mygo.Separator(),
			{Label: "Quit", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
		}),
	})
	if err != nil {
		slog.Error("create tray icon", "error", err)
		return
	}
	if err := tray.SetIconSize(d.icon, false, 16, 16); err != nil {
		slog.Error("set tray icon", "error", err)
	}
	tray.OnClick(toggle)
	mygo.RunOnMain(func() { d.tray = tray })
}
