package fetch

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

// Damage to these alone leaves a chart playable, so they are dropped instead of
// failing the extraction. Notes, song.ini and audio are essential.
var cosmeticExt = []string{
	".webm", ".mp4", ".avi", ".mkv", ".mov", ".m4v", // background video
	".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp", // album art, backgrounds, highways
}

// How 7-Zip reports a damaged file. The colon keeps sentences such as "Data
// Error in encrypted file" apart.
var damagedRe = regexp.MustCompile(`^ERROR: (?:CRC Failed|Data Error) : (.+)$`)

// The file names that follow what 7-Zip says about a file.
var namedRe = regexp.MustCompile(`(?m)^((?:ERROR|WARNING): [^:\n]+?) : .*$`)

// Extract unpacks a zip, 7z, rar, tar or gzip archive into destDir with the
// 7-Zip in sevenZipDir. A name ending in ".001" is read together with the
// volumes that follow it. A compressed tar yields the tar. Nothing is written
// outside destDir: 7-Zip fails on a relative symbolic link that leads out of it
// and moves the target of an absolute one inside.
//
// It returns the names of damaged cosmetic files that were left out. Damage to
// anything else is ErrCorrupted or ErrNotArchive.
func Extract(ctx context.Context, sevenZipDir, archivePath, destDir string) ([]string, error) {
	bin := platform.SevenZipBinaryName()
	exe := filepath.Join(sevenZipDir, bin)
	// Without a directory the name alone would be looked up in PATH.
	if _, err := os.Stat(exe); err != nil || sevenZipDir == "" {
		return nil, fmt.Errorf("%s not found in %s (check the 7-Zip path in Settings)", bin, sevenZipDir)
	}
	platform.EnsureExecutable(exe)

	res, err := platform.Run(ctx, exe, []string{
		"x", "-y",
		"-p",        // an encrypted archive fails instead of asking for a password
		"-spd",      // "*" and "?" in the name of the archive are not wildcards
		"-sccUTF-8", // names of damaged files are read back from the output
		"-o" + destDir, "--", archivePath,
	}, nil)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, fmt.Errorf("Extraction failed: %w", err)
	case res.Code == 0:
		return nil, nil
	}

	output := res.Stdout + "\n" + res.Stderr
	// Names may hold any of the phrases looked for.
	lower := strings.ToLower(namedRe.ReplaceAllString(strings.ReplaceAll(output, archivePath, ""), "$1"))
	contains := func(phrases ...string) bool {
		return slices.ContainsFunc(phrases, func(p string) bool { return strings.Contains(lower, p) })
	}
	broken := contains("headers error", "wrong password")
	// A cut off archive has lost files that are not reported one by one.
	truncated := contains("unexpected end of")
	if res.Code == 2 && !broken && !truncated {
		if damaged := cosmeticDamage(res.Stderr); len(damaged) > 0 {
			slog.Warn("skipping damaged files", "archive", archivePath, "files", damaged)
			return removeDamaged(destDir, damaged)
		}
	}

	cause := fmt.Errorf("7z code %d: %.4000s", res.Code, strings.TrimSpace(output))
	switch {
	case broken || contains("crc failed", "data error"):
		return nil, fail(ErrCorrupted, cause)
	case contains("cannot open the file as", "can not open file as archive", "is not archive"):
		return nil, fail(ErrNotArchive, cause)
	case truncated:
		return nil, fail(ErrCorrupted, cause)
	}
	slog.Warn("extraction failed", "archive", archivePath, "error", cause)
	shown := res.Stderr
	if shown == "" {
		shown = res.Stdout
	}
	lines := strings.Split(strings.ReplaceAll(shown, "\r", ""), "\n")
	return nil, fmt.Errorf("Extraction failed (7z code %d): %.220s", res.Code, strings.Join(lines[:min(len(lines), 3)], " | "))
}

// cosmeticDamage returns the damaged files if damage to cosmetic ones is all
// that 7-Zip complains about, and otherwise nil.
func cosmeticDamage(stderr string) []string {
	var damaged []string
	for line := range strings.Lines(stderr) {
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "ERROR:") {
			continue
		}
		match := damagedRe.FindStringSubmatch(line)
		if match == nil || !slices.Contains(cosmeticExt, strings.ToLower(path.Ext(match[1]))) {
			return nil
		}
		damaged = append(damaged, match[1])
	}
	return damaged
}

// removeDamaged deletes what 7-Zip wrote of the damaged files and returns their
// names.
func removeDamaged(destDir string, damaged []string) ([]string, error) {
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return nil, fmt.Errorf("Extraction failed: %w", err)
	}
	defer root.Close()
	var names []string
	for _, name := range damaged {
		// The stored name is reported, which may hold ".." that 7-Zip leaves
		// out when writing.
		rel := strings.TrimPrefix(path.Clean("/"+filepath.ToSlash(name)), "/")
		if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("removing a damaged file", "name", rel, "error", err)
		}
		if base := path.Base(rel); !slices.Contains(names, base) {
			names = append(names, base)
		}
	}
	return names, nil
}
