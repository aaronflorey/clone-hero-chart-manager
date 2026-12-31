package editorui

import (
	"log/slog"
	"path/filepath"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/ui"
)

// Editors keeps the editor windows. Its methods may be called from any
// goroutine.
type Editors struct {
	// windows are used on the main thread only.
	windows map[*window]bool
}

// New has no windows yet.
func New() *Editors { return &Editors{windows: map[*window]bool{}} }

type window struct {
	win  *mygo.Window
	view *view
	// asking is set while the question about unsaved changes shows.
	asking bool
}

// Open shows the editor for a song folder or a notes file, or for nothing yet
// when path is empty. A chart already open comes to the front.
func (e *Editors) Open(path string) {
	mygo.RunOnMain(func() {
		var empty *window
		for w := range e.windows {
			switch sess := w.view.current.Peek(); {
			case sess == nil:
				empty = w
			case path != "" && filepath.Clean(sess.folder) == filepath.Clean(path):
				w.win.Show()
				w.win.Focus()
				return
			}
		}
		if empty != nil {
			empty.win.Show()
			empty.win.Focus()
			if path != "" {
				empty.win.Update(func() { empty.view.open(path) })
			}
			return
		}
		e.create(path)
	})
}

func (e *Editors) create(path string) {
	w := &window{}
	w.view = newView(w)
	built := false
	w.win = mygo.NewWindow(mygo.WindowOptions{
		Title:           "Chart Editor",
		Width:           1400,
		Height:          820,
		MinWidth:        1000,
		MinHeight:       600,
		BackgroundColor: "#0e0e10",
		StateKey:        "chart-editor",
		Content: ui.View(func() {
			w.view.build()
			if !built && path != "" {
				built = true
				// The view's signals may not be written while it is made.
				ui.Current().Post(func() { w.view.open(path) })
			}
		}),
	})
	e.windows[w] = true
	w.win.OnClosed(func() { delete(e.windows, w) })
	w.win.OnClose(func(ev *mygo.CloseEvent) {
		if w.view.modified() {
			ev.PreventDefault()
			w.askToSave(ev.Quitting)
		}
	})
}

// askToSave asks what to do with unsaved changes before closing, and goes on
// quitting if that is why the window was closing.
func (w *window) askToSave(quitting bool) {
	if w.asking {
		return
	}
	w.asking = true
	w.win.Show()
	go func() {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:  w.win,
			Type:    mygo.MessageQuestion,
			Message: "Save changes to this chart before closing?",
			Buttons: []string{"Save", "Don't Save", "Cancel"},
		})
		w.win.Update(func() {
			w.asking = false
			done := func() {
				w.win.Destroy()
				if quitting {
					mygo.App.Quit()
				}
			}
			switch {
			case err != nil:
				slog.Warn("ask to save", "error", err)
			case res.Button == 0:
				w.view.save(false, done)
			case res.Button == 1:
				done()
			}
		})
	}()
}

func (w *window) pick(folder bool, done func(string)) {
	go func() {
		options := mygo.OpenDialogOptions{Parent: w.win, Title: "Open a chart file", Directory: folder}
		if folder {
			options.Title = "Open a song folder"
		} else {
			options.Filters = []mygo.FileFilter{{Name: "Charts", Extensions: []string{"chart", "mid"}}}
		}
		paths, err := mygo.Dialog.Open(options)
		if err != nil {
			slog.Warn("pick chart", "error", err)
			return
		}
		if len(paths) > 0 {
			w.win.Update(func() { done(paths[0]) })
		}
	}()
}

func (w *window) confirm(message, detail, yes string, done func(bool)) {
	go func() {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent: w.win, Type: mygo.MessageWarning, Message: message, Detail: detail,
			Buttons: []string{"Cancel", yes}, DestructiveButtons: []int{1},
		})
		w.win.Update(func() { done(err == nil && res.Button == 1) })
	}()
}

func (w *window) report(message string, err error) {
	go mygo.Dialog.Error(message, err.Error())
}

func (w *window) setTitle(title string) { w.win.SetTitle(title) }

func (w *window) close() { w.win.Close() }
