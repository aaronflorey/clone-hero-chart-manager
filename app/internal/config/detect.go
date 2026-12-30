package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

// SearchRoots lists the directories next to which shipped tools and the game
// are looked for: the resources directory, the executable's folder, and for
// development the working directory and its parent.
func SearchRoots(resourcesDir string) []string {
	roots := []string{resourcesDir}
	if exe, err := os.Executable(); err == nil {
		roots = append(roots, filepath.Dir(exe))
	}
	if cwd, err := os.Getwd(); err == nil {
		roots = append(roots, cwd, filepath.Dir(cwd))
	}
	var unique []string
	for _, r := range roots {
		if r != "" && !slices.Contains(unique, r) {
			unique = append(unique, r)
		}
	}
	return unique
}

// findFile looks for a file by name, ignoring case, at most maxDepth folders
// below the roots. Files of a folder win over those further down.
func findFile(roots []string, name string, maxDepth int) string {
	var walk func(dir string, depth int) string
	walk = func(dir string, depth int) string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return ""
		}
		for _, e := range entries {
			if strings.EqualFold(e.Name(), name) {
				full := filepath.Join(dir, e.Name())
				if info, err := os.Stat(full); err == nil && info.Mode().IsRegular() {
					return full
				}
			}
		}
		if depth >= maxDepth {
			return ""
		}
		for _, e := range entries {
			full := filepath.Join(dir, e.Name())
			if info, err := os.Stat(full); err == nil && info.IsDir() {
				if hit := walk(full, depth+1); hit != "" {
					return hit
				}
			}
		}
		return ""
	}
	for _, root := range roots {
		if hit := walk(root, 0); hit != "" {
			return hit
		}
	}
	return ""
}

// under lists the named folders of all roots, a name at a time.
func under(roots []string, names ...string) []string {
	var dirs []string
	for _, name := range names {
		for _, r := range roots {
			dirs = append(dirs, filepath.Join(r, name))
		}
	}
	return dirs
}

// detect7zDir looks for the folder of 7-Zip, which unpacks archives: shipped in
// "7zip", or unpacked under "native" in development.
func detect7zDir(roots []string) string {
	dirs := under(roots, "7zip", "native/7zip", "native/7zip-mac", "native/7zip-linux")
	if hit := findFile(dirs, platform.SevenZipBinaryName(), 2); hit != "" {
		return filepath.Dir(hit)
	}
	return ""
}

// detectOnyx looks for the Onyx converter: shipped in "onyx", or unpacked
// under "native" in development.
func detectOnyx(roots []string) string {
	dirs := under(roots, "onyx", "native/onyx", "native/onyx-mac", "native/onyx-linux")
	// The binary sits deep inside Onyx.app and the unpacked AppImage.
	return findFile(dirs, platform.OnyxBinaryName(), 5)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// firstExisting returns the first candidate that exists, or else fallback.
func firstExisting(fallback string, candidates ...string) string {
	for _, c := range candidates {
		if exists(c) {
			return c
		}
	}
	return fallback
}

// detectSongsDir finds the Clone Hero Songs folder.
func detectSongsDir(roots []string) string {
	// An unknown home leaves relative candidates that simply do not exist.
	home, _ := os.UserHomeDir()
	in := func(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }

	if platform.IsMac {
		visible := in("Clone Hero", "Songs")
		return firstExisting(visible,
			visible,
			in("Documents", "Clone Hero", "Songs"),
			in("Music", "Clone Hero", "Songs"),
			in("Downloads", "Clone Hero", "Songs"),
			in("Applications", "Clone Hero", "Songs"),
			in("Library", "Application Support", "com.srylain.CloneHero", "Songs"),
		)
	}
	if platform.IsLinux {
		native := in(".clonehero", "Songs")
		return firstExisting(native,
			native,
			// Flatpak.
			in(".var", "app", "net.clonehero.CloneHero", "data", "CloneHero", "Songs"),
			in(".var", "app", "net.clonehero.CloneHero", "data", "Songs"),
			in("Clone Hero", "Songs"),
			in("Documents", "Clone Hero", "Songs"),
			in("Music", "Clone Hero", "Songs"),
			in("Downloads", "Clone Hero", "Songs"),
			in(".local", "share", "Clone Hero", "Songs"),
		)
	}

	// Windows: the game may be in or above any search root.
	for _, dir := range roots {
		for range 4 {
			if exists(filepath.Join(dir, platform.CloneHeroArtifactName())) {
				return filepath.Join(dir, "Songs")
			}
			if exists(filepath.Join(dir, "Clone Hero_Data")) && exists(filepath.Join(dir, "Songs")) {
				return filepath.Join(dir, "Songs")
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return `G:\Clone Hero\Songs`
}
