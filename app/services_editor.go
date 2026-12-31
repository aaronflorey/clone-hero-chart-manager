package main

import (
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/editorui"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
)

// Editor opens the chart editor, which has windows of its own.
type Editor struct {
	roots   *roots.Roots
	editors *editorui.Editors
}

// Open shows the editor on a song folder of the library, or with nothing open
// for an empty path.
func (e *Editor) Open(rel string) error {
	path := ""
	if rel != "" {
		resolved, err := e.roots.Resolve(rel)
		if err != nil {
			return err
		}
		path = resolved.Abs
	}
	e.editors.Open(path)
	return nil
}
