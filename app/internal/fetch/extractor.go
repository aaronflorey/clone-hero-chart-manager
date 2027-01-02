package fetch

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode/v2"
	"go4.org/readerutil"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

// Damage to these alone leaves a chart playable, so they are dropped instead of
// failing the extraction. Notes, song.ini and audio are essential.
var cosmeticExt = []string{
	".webm", ".mp4", ".avi", ".mkv", ".mov", ".m4v", // background video
	".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp", // album art, backgrounds, highways
}

// What an archive of each format starts with. A file that has all of it and
// cannot be read is a damaged archive, any other is no archive.
var signatures = map[string]string{
	".zip": "PK\x03\x04",
	".7z":  "7z\xbc\xaf\x27\x1c",
	".rar": "Rar!\x1a\x07",
	".gz":  "\x1f\x8b",
}

var errChecksum = errors.New("checksum error")

// Extract unpacks a zip, 7z, rar or gzip archive into destDir, recognized by its
// content. A name ending in ".001" is read together with the volumes that follow
// it. A compressed tar yields the tar. Nothing is written outside destDir. A
// link to a file of the archive becomes a copy of that file, other links are
// left out.
//
// It returns the names of damaged cosmetic files that were left out. Damage to
// anything else is ErrCorrupted or ErrNotArchive.
func Extract(ctx context.Context, archivePath, destDir string) ([]string, error) {
	format := ArchiveExt(archivePath)
	if format == "" {
		return nil, fail(ErrNotArchive, fmt.Errorf("%s has no archive signature", archivePath))
	}
	volumes, size, closeVolumes, err := openVolumes(archivePath)
	if err != nil {
		return nil, fmt.Errorf("Extraction failed: %w", err)
	}
	defer closeVolumes()

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, fmt.Errorf("Extraction failed: %w", err)
	}
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return nil, fmt.Errorf("Extraction failed: %w", err)
	}
	defer root.Close()

	u := &unpacker{ctx: ctx, archive: archivePath, format: format, root: root}
	data := io.NewSectionReader(volumes, 0, size)
	switch format {
	case ".zip":
		err = u.zip(volumes, size)
	case ".7z":
		err = u.sevenZip(volumes, size)
	case ".rar":
		err = u.rar(data)
	case ".gz":
		err = u.gzip(data)
	}
	if err == nil {
		err = u.copyLinked()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if len(u.skipped) > 0 {
		slog.Warn("skipping damaged files", "archive", archivePath, "files", u.skipped)
	}
	return u.skipped, nil
}

// openVolumes opens the archive, which for a name ending in ".001" is the
// concatenation of it and the volumes that follow.
func openVolumes(archivePath string) (io.ReaderAt, int64, func(), error) {
	var files []*os.File
	closeAll := func() {
		for _, f := range files {
			_ = f.Close()
		}
	}
	var parts []readerutil.SizeReaderAt
	name, split := strings.CutSuffix(archivePath, ".001")
	for i, next := 1, archivePath; ; i, next = i+1, fmt.Sprintf("%s.%03d", name, i+1) {
		f, err := os.Open(next)
		if i > 1 && errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			closeAll()
			return nil, 0, nil, err
		}
		files = append(files, f)
		info, err := f.Stat()
		if err != nil {
			closeAll()
			return nil, 0, nil, err
		}
		parts = append(parts, io.NewSectionReader(f, 0, info.Size()))
		if !split {
			break
		}
	}
	joined := readerutil.NewMultiReaderAt(parts...)
	return joined, joined.Size(), closeAll, nil
}

// unpacker writes the files of one archive below root.
type unpacker struct {
	ctx             context.Context
	archive, format string
	root            *os.Root
	skipped         []string
	links           []link
}

// link is a file of the archive that has the content of another one.
type link struct {
	name, target string
	// stored is set if the archive holds the content once, for both: without
	// it the file is lost, not just a convenience.
	stored bool
}

// unreadable is the failure to read the archive itself.
func (u *unpacker) unreadable(cause error) error {
	signature := signatures[u.format]
	if string(head(u.archive, len(signature))) == signature {
		return fail(ErrCorrupted, cause)
	}
	return fail(ErrNotArchive, cause)
}

// damaged handles a file that cannot be decoded. A nil error means that the
// extraction goes on without it.
func (u *unpacker) damaged(name string, cause error) error {
	// A cut off archive has lost files that are not reported one by one.
	truncated := errors.Is(cause, io.ErrUnexpectedEOF) || errors.Is(cause, rardecode.ErrUnexpectedArcEnd)
	var encrypted *sevenzip.ReadError
	if truncated || errors.As(cause, &encrypted) && encrypted.Encrypted ||
		!slices.Contains(cosmeticExt, strings.ToLower(path.Ext(name))) {
		return fail(ErrCorrupted, fmt.Errorf("%s: %w", name, cause))
	}
	if base := path.Base(name); !slices.Contains(u.skipped, base) {
		u.skipped = append(u.skipped, base)
	}
	return nil
}

// localPath turns a stored name into a path below the destination, or "" if
// nothing is left of it.
func localPath(stored string) string {
	name := path.Clean("/" + strings.ReplaceAll(stored, `\`, "/"))[1:]
	if !platform.IsWindows || name == "" {
		return name
	}
	parts := strings.Split(name, "/")
	for i, part := range parts {
		part = strings.TrimRight(forbiddenNameRe.ReplaceAllString(part, "_"), " .")
		// Device names such as "NUL" are not local.
		if !filepath.IsLocal(part) {
			part = "_" + part
		}
		parts[i] = part
	}
	return strings.Join(parts, "/")
}

func (u *unpacker) mkdir(stored string) error {
	name := localPath(stored)
	if name == "" {
		return nil
	}
	if err := u.root.MkdirAll(name, 0o755); err != nil {
		return fmt.Errorf("Extraction failed: %w", err)
	}
	return nil
}

// symlink notes a symbolic link, to be filled in once its target is written.
func (u *unpacker) symlink(name, target string) {
	target = strings.ReplaceAll(target, `\`, "/")
	resolved := path.Join(path.Dir(localPath(name)), target)
	if path.IsAbs(target) || !filepath.IsLocal(resolved) {
		slog.Warn("not extracting a link that leads outside", "archive", u.archive, "name", name, "target", target)
		return
	}
	u.links = append(u.links, link{name: name, target: resolved})
}

// symlinkFrom reads the target of a symbolic link stored as its content.
func (u *unpacker) symlinkFrom(name string, content io.Reader) error {
	target, err := io.ReadAll(io.LimitReader(content, 4096))
	if err != nil {
		return u.damaged(name, err)
	}
	u.symlink(name, string(target))
	return nil
}

// copyLinked writes the files that have the content of another one.
func (u *unpacker) copyLinked() error {
	for _, l := range u.links {
		target, err := u.root.Open(l.target)
		if err == nil {
			var info fs.FileInfo
			if info, err = target.Stat(); err == nil && !info.Mode().IsRegular() {
				err = errors.New("not a file")
			}
			if err == nil {
				err = u.save(l.name, info.Mode(), target)
				_ = target.Close()
				if err != nil {
					return err
				}
				continue
			}
			_ = target.Close()
		}
		if l.stored {
			if err := u.damaged(l.name, err); err != nil {
				return err
			}
			continue
		}
		slog.Warn("not extracting a link", "archive", u.archive, "name", l.name, "error", err)
	}
	return nil
}

// save writes one file of the archive.
func (u *unpacker) save(stored string, mode fs.FileMode, content io.Reader) error {
	name := localPath(stored)
	if name == "" {
		return nil
	}
	if err := u.root.MkdirAll(path.Dir(name), 0o755); err != nil {
		return fmt.Errorf("Extraction failed: %w", err)
	}
	perm := fs.FileMode(0o644)
	if mode&0o111 != 0 {
		perm = 0o755
	}
	out, err := u.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return fmt.Errorf("Extraction failed: %w", err)
	}
	// Tells a damaged archive apart from a disk that cannot be written.
	source := &sourceReader{ctx: u.ctx, r: content}
	_, err = io.Copy(out, source)
	err = errors.Join(err, out.Close())
	switch {
	case u.ctx.Err() != nil:
		return u.ctx.Err()
	case source.err != nil:
		if err := u.root.Remove(name); err != nil {
			slog.Warn("removing a damaged file", "name", name, "error", err)
		}
		return u.damaged(name, source.err)
	case err != nil:
		return fmt.Errorf("Extraction failed: %w", err)
	}
	return nil
}

// sourceReader remembers why reading failed and stops when ctx ends.
type sourceReader struct {
	ctx context.Context
	r   io.Reader
	err error
}

func (s *sourceReader) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := s.r.Read(p)
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}

func (u *unpacker) zip(data io.ReaderAt, size int64) error {
	r, err := zip.NewReader(data, size)
	if err != nil {
		return u.unreadable(err)
	}
	for _, f := range r.File {
		if err := u.ctx.Err(); err != nil {
			return err
		}
		name := f.Name
		if !utf8.ValidString(name) {
			name = platform.DecodeOEM(name)
		}
		switch mode := f.Mode(); {
		case f.Flags&0x1 != 0:
			return fail(ErrCorrupted, fmt.Errorf("%s is encrypted", name))
		case mode.IsDir():
			err = u.mkdir(name)
		case !mode.IsRegular() && mode&fs.ModeSymlink == 0:
			slog.Warn("not extracting a special file", "archive", u.archive, "name", name)
		default:
			content, openErr := f.Open()
			switch {
			case errors.Is(openErr, zip.ErrAlgorithm):
				return fmt.Errorf("Extraction failed: %q uses an unsupported zip compression (method %d)", name, f.Method)
			case openErr != nil:
				err = u.damaged(name, openErr)
			case mode&fs.ModeSymlink != 0:
				err = u.symlinkFrom(name, content)
				_ = content.Close()
			default:
				err = u.save(name, mode, content)
				_ = content.Close()
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (u *unpacker) sevenZip(data io.ReaderAt, size int64) error {
	r, err := sevenzip.NewReader(data, size)
	if err != nil {
		return u.unreadable(err)
	}
	for _, f := range r.File {
		if err := u.ctx.Err(); err != nil {
			return err
		}
		switch mode := f.FileInfo().Mode(); {
		case mode.IsDir():
			err = u.mkdir(f.Name)
		case !mode.IsRegular() && mode&fs.ModeSymlink == 0:
			slog.Warn("not extracting a special file", "archive", u.archive, "name", f.Name)
		default:
			content, openErr := f.Open()
			if openErr != nil {
				err = u.damaged(f.Name, openErr)
				break
			}
			// The reader does not check file contents itself. 0 is also what
			// a file without a stored checksum has.
			var checked io.Reader = content
			if f.CRC32 != 0 {
				checked = &crcReader{r: content, sum: crc32.NewIEEE(), want: f.CRC32}
			}
			if mode&fs.ModeSymlink != 0 {
				err = u.symlinkFrom(f.Name, checked)
			} else {
				err = u.save(f.Name, mode, checked)
			}
			_ = content.Close()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// crcReader fails at the end of data that does not have the wanted checksum.
type crcReader struct {
	r    io.Reader
	sum  hash.Hash32
	want uint32
}

func (c *crcReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.sum.Write(p[:n])
	if err == io.EOF && c.sum.Sum32() != c.want {
		err = errChecksum
	}
	return n, err
}

func (u *unpacker) rar(data io.Reader) error {
	var r *rardecode.Reader
	if strings.HasSuffix(u.archive, ".001") {
		joined, err := rardecode.NewReader(data)
		if err != nil {
			return u.unreadable(err)
		}
		r = joined
	} else {
		// Opening by name follows the volumes of a multi-volume RAR.
		opened, err := rardecode.OpenReader(u.archive)
		if err != nil {
			return u.unreadable(err)
		}
		defer opened.Close()
		r = &opened.Reader
	}

	for first := true; ; first = false {
		header, err := r.Next()
		if u.ctx.Err() != nil {
			return u.ctx.Err()
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if first {
				return u.unreadable(err)
			}
			return fail(ErrCorrupted, err)
		}
		switch {
		case header.Encrypted:
			err = fail(ErrCorrupted, fmt.Errorf("%s is encrypted", header.Name))
		case header.IsDir:
			err = u.mkdir(header.Name)
		case header.LinkType == rardecode.LinkTypeFileCopy || header.LinkType == rardecode.LinkTypeHardLink:
			u.links = append(u.links, link{header.Name, localPath(header.LinkTarget), true})
		case header.LinkType != rardecode.LinkTypeNone:
			u.symlink(header.Name, header.LinkTarget)
		case header.Mode()&fs.ModeSymlink != 0:
			// RAR 4 stores the target as the content.
			err = u.symlinkFrom(header.Name, r)
		case !header.Mode().IsRegular():
			slog.Warn("not extracting a special file", "archive", u.archive, "name", header.Name)
		default:
			err = u.save(header.Name, header.Mode(), r)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (u *unpacker) gzip(data io.Reader) error {
	content, err := gzip.NewReader(data)
	if err != nil {
		return u.unreadable(err)
	}
	// The stored name, or else that of the archive without its extension.
	name := path.Base("/" + content.Name)
	if content.Name == "" {
		name = filepath.Base(u.archive)
		if stem, ok := strings.CutSuffix(name, ".tgz"); ok {
			name = stem + ".tar"
		} else {
			name = strings.TrimSuffix(name, ".gz")
		}
	}
	return u.save(name, 0o644, content)
}
