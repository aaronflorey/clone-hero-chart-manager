//go:build linux || darwin

package games

import (
	"io/fs"
	"os"
	"path/filepath"
)

// find returns the first entry below dir that match accepts, looking at most
// maxDepth folders down. Entries of a folder win over those further down.
// Folders that skip rejects are not entered; symlinked folders never are.
func find(dir string, maxDepth int, match, skip func(fs.DirEntry) bool) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if match(e) {
			return filepath.Join(dir, e.Name())
		}
	}
	if maxDepth <= 0 {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() && !skip(e) {
			if hit := find(filepath.Join(dir, e.Name()), maxDepth-1, match, skip); hit != "" {
				return hit
			}
		}
	}
	return ""
}
