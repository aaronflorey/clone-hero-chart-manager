package fetch

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sync/errgroup"
)

// ioConcurrency bounds the files open at once while a tree is checked.
const ioConcurrency = 8

// head returns the first n bytes of a file, fewer if it is shorter and none if
// it cannot be read.
func head(path string, n int) []byte {
	// Only regular files: opening a FIFO would block.
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	buf := make([]byte, n)
	read, err := io.ReadFull(file, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	return buf[:read]
}

// IsConFile reports whether path is a Rock Band package (Xbox STFS).
func IsConFile(path string) bool {
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, ".rb3con") || strings.HasSuffix(lower, ".con") {
		return true
	}
	switch string(head(path, 4)) {
	case "CON ", "LIVE", "PIRS":
		return true
	}
	return false
}

// magicExt is the extension matching the archive signature of b, or "".
func magicExt(b []byte) string {
	switch s := string(b); {
	case strings.HasPrefix(s, "PK"):
		return ".zip"
	case strings.HasPrefix(s, "7z\xbc\xaf"):
		return ".7z"
	case strings.HasPrefix(s, "Rar!"):
		return ".rar"
	case strings.HasPrefix(s, "\x1f\x8b"):
		return ".gz"
	}
	return ""
}

// ArchiveExt returns ".zip", ".7z", ".rar" or ".gz" according to the content of
// the file, or "" if it is none of those.
func ArchiveExt(path string) string { return magicExt(head(path, 6)) }

// IsArchiveByMagic reports whether the content of the file is an archive. It is
// more reliable than the name: Google Drive downloads have no extension.
func IsArchiveByMagic(path string) bool { return ArchiveExt(path) != "" }

// IsHTMLFile reports whether the file starts like a web page, which a link
// returns instead of a song.
func IsHTMLFile(path string) bool {
	b := head(path, 64)
	// Whitespace as it reads in Latin-1.
	for len(b) > 0 && strings.IndexByte("\t\n\v\f\r \xa0", b[0]) >= 0 {
		b = b[1:]
	}
	start := strings.ToLower(string(b))
	return strings.HasPrefix(start, "<!doctype") || strings.HasPrefix(start, "<html") || strings.HasPrefix(start, "<?xml")
}

// walkTree calls collect for every directory down to maxDepth with the regular
// files in it, parents before children. Unreadable directories are skipped.
func walkTree(ctx context.Context, dir string, maxDepth int, collect func(dir string, files []string)) error {
	if err := ctx.Err(); err != nil || maxDepth < 0 {
		return err
	}
	// The entries read before an error are still worth looking at.
	entries, _ := os.ReadDir(dir)
	var files, dirs []string
	for _, e := range entries {
		switch {
		case e.IsDir():
			dirs = append(dirs, filepath.Join(dir, e.Name()))
		case e.Type().IsRegular():
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	collect(dir, files)
	for _, sub := range dirs {
		if err := walkTree(ctx, sub, maxDepth-1, collect); err != nil {
			return err
		}
	}
	return nil
}

// findFiles returns the files of a tree that match, in walk order.
func findFiles(ctx context.Context, root string, maxDepth int, match func(string) bool) ([]string, error) {
	var found []string
	err := walkTree(ctx, root, maxDepth, func(_ string, files []string) {
		keep := make([]bool, len(files))
		var group errgroup.Group
		group.SetLimit(ioConcurrency)
		for i, path := range files {
			group.Go(func() error {
				keep[i] = match(path)
				return nil
			})
		}
		_ = group.Wait()
		for i, path := range files {
			if keep[i] {
				found = append(found, path)
			}
		}
	})
	return found, err
}

// FindConFiles returns the Rock Band packages under root, which may also be a
// single file. The only errors are those of ctx.
func FindConFiles(ctx context.Context, root string) ([]string, error) {
	if info, err := os.Stat(root); err == nil && info.Mode().IsRegular() {
		if IsConFile(root) {
			return []string{root}, ctx.Err()
		}
		return nil, ctx.Err()
	}
	return findFiles(ctx, root, 6, IsConFile)
}

// FindArchiveFiles returns the archives under root, recognized by content. The
// only errors are those of ctx.
func FindArchiveFiles(ctx context.Context, root string) ([]string, error) {
	return findFiles(ctx, root, 8, IsArchiveByMagic)
}

// FindDTXEntries returns what to import from a DTXMania tree. A set.def stands
// for a whole song. Without any, one .dtx or .gda per directory is taken: the
// others there are difficulties of the same song. The only errors are those of
// ctx.
func FindDTXEntries(ctx context.Context, root string) ([]string, error) {
	var setDefs, charts []string
	err := walkTree(ctx, root, 6, func(_ string, files []string) {
		haveChart := false
		for _, path := range files {
			switch name := strings.ToLower(filepath.Base(path)); {
			case name == "set.def":
				if hasBytes(path) {
					setDefs = append(setDefs, path)
				}
			case !haveChart && (strings.HasSuffix(name, ".dtx") || strings.HasSuffix(name, ".gda")):
				if hasBytes(path) {
					haveChart = true
					charts = append(charts, path)
				}
			}
		}
	})
	if len(setDefs) > 0 {
		return setDefs, err
	}
	return charts, err
}

// hasBytes reports a non-empty file; an empty one would only fail to convert.
func hasBytes(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}
