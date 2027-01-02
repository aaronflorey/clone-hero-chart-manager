package config

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

// SearchRoots lists the directories next to which the game is looked for: the resources directory, the executable's folder, and for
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
