package desktop

import "github.com/auron-labs/mygo"

// setMenu installs the macOS menu bar, without which the app has none of the
// standard shortcuts. Elsewhere the window has no menu.
func (d *Desktop) setMenu() {
	mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Label: mygo.App.Name(), Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Label: "Edit", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleUndo},
			{Role: mygo.RoleRedo},
			mygo.Separator(),
			{Role: mygo.RoleCut},
			{Role: mygo.RoleCopy},
			{Role: mygo.RolePaste},
			{Role: mygo.RoleSelectAll},
		}},
		{Label: "View", Submenu: []*mygo.MenuItem{
			{Label: "Show Window", Accelerator: "Cmd+Shift+O", Click: func(*mygo.MenuItem, *mygo.Window) { d.Reveal() }},
			{Label: "Toggle Maximize", Accelerator: "Cmd+Ctrl+F", Click: func(*mygo.MenuItem, *mygo.Window) { d.ToggleMaximize() }},
			mygo.Separator(),
			{Role: mygo.RoleReload},
			{Role: mygo.RoleToggleDevTools},
		}},
		{Label: "Window", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleMinimize},
			// Closing hides: the app lives on in the Dock and the tray.
			{Label: "Close", Accelerator: "Cmd+W", Click: func(_ *mygo.MenuItem, focused *mygo.Window) {
				switch {
				// Other windows, as the chart editor's, close for good.
				case focused != nil && focused != d.window:
					focused.Close()
				case d.window != nil:
					d.hide()
				}
			}},
		}},
	}))
}
