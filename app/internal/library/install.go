package library

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/foldertmpl"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/sng"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songmeta"
)

const (
	installDepth = 6
	// sampleDepth and sampleFiles bound the file list of "No song found".
	sampleDepth = 4
	sampleFiles = 12
)

var (
	forbiddenRe     = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
	spaceRunRe      = regexp.MustCompile(`[` + songid.SpaceClass + `]+`)
	rawPS3Re        = regexp.MustCompile(`\.mid_edat\b|\.milo_ps3\b|songs\.dta`)
	leadingIntRe    = regexp.MustCompile(`^[` + songid.SpaceClass + `]*([+-]?[0-9]+)`)
	lastExtRe       = regexp.MustCompile(`\.[^.]+$`)
	threeLettersRe  = regexp.MustCompile(`[a-zA-Z]{3}`)
	meaninglessRe   = regexp.MustCompile(`^(?:` + songid.FoldASCII("download") + `|` + songid.FoldASCII("uc") + `|` + songid.FoldASCII("file") + `)(\.|$)`)
	nameAndExtRe    = regexp.MustCompile(`^(.*?)(\.[a-zA-Z0-9]{1,6})?$`)
	errTargetEscape = errors.New("Invalid target subfolder (must stay inside the Songs library).")
)

// sanitize turns a database or file name into a folder or file name.
func sanitize(name string) string {
	name = songid.Trim(spaceRunRe.ReplaceAllString(forbiddenRe.ReplaceAllString(name, ""), " "))
	if units := utf16.Encode([]rune(name)); len(units) > 120 {
		name = string(utf16.Decode(units[:120]))
	}
	if name = foldertmpl.PortableName(name); name == "" {
		return "Unknown"
	}
	return name
}

// findSongFolders returns the folders below root that hold a song. Links can lead
// to a folder many times over; it counts once.
func findSongFolders(root string) []string {
	var found []string
	visited := map[string]int{} // the least depth each folder was seen at
	songs := map[string]bool{}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > installDepth {
			return
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			resolved = dir // some Windows volumes cannot resolve paths
		}
		if seen, ok := visited[resolved]; songs[resolved] || ok && seen <= depth {
			return
		}
		visited[resolved] = depth
		names, err := dirNames(dir)
		if err != nil {
			return // root may be a file
		}
		for _, name := range names {
			if isSongMarker(name) {
				found = append(found, dir)
				songs[resolved] = true
				return
			}
		}
		for _, name := range names {
			if full := filepath.Join(dir, name); isDir(full) {
				walk(full, depth+1)
			}
		}
	}
	walk(root, 0)
	return found
}

// walkFiles calls visit for the files below dir, following links, until it
// returns false. rel is slash separated.
func walkFiles(dir, rel string, depth, maxDepth int, visit func(path, rel string, info fs.FileInfo) bool) bool {
	if depth > maxDepth {
		return true
	}
	names, err := dirNames(dir)
	if err != nil {
		return true
	}
	for _, name := range names {
		full := filepath.Join(dir, name)
		info, err := os.Stat(full)
		if err != nil {
			continue
		}
		r := name
		if rel != "" {
			r = rel + "/" + name
		}
		if info.IsDir() {
			if !walkFiles(full, r, depth+1, maxDepth, visit) {
				return false
			}
		} else if !visit(full, r, info) {
			return false
		}
	}
	return true
}

// findSNGFiles returns the loose .sng files in root, which may itself be one.
func findSNGFiles(root string) []string {
	info, err := os.Stat(root)
	if err == nil && info.Mode().IsRegular() {
		if isSNGName(root) {
			return []string{root}
		}
		return nil
	}
	var found []string
	walkFiles(root, "", 0, installDepth, func(path, _ string, info fs.FileInfo) bool {
		if info.Mode().IsRegular() && isSNGName(path) {
			found = append(found, path)
		}
		return true
	})
	return found
}

// noSongError explains why content holds nothing to install.
func noSongError(root string) error {
	var sample []string
	walkFiles(root, "", 0, sampleDepth, func(_, rel string, _ fs.FileInfo) bool {
		sample = append(sample, rel)
		return len(sample) < sampleFiles
	})
	// Raw PS3 Rock Band content can be neither played nor converted.
	if rawPS3Re.MatchString(songid.ToLower(strings.Join(sample, " "))) {
		return errors.New("This is raw Rock Band 3 PS3 source content (encrypted .mid_edat / .milo_ps3 files), not a Clone Hero chart. It cannot be converted without Sony PS3 EDAT keys. Try the Xbox 360 or native Clone Hero version of this song instead.")
	}
	list := "\nThe archive appears to be empty."
	if len(sample) > 0 {
		list = "\nFound files: " + strings.Join(sample, ", ")
	}
	return errors.New("No song found in the content (looking for song.ini / notes.chart / notes.mid / .sng)." + list +
		"\nThis archive may not be Clone Hero–compatible (e.g. a raw Rock Band PS3 PKG without a converted chart).")
}

// target is the folder a song is installed into (Songs, the chosen subfolder
// and the template's subfolders) and the template's name for the chart. source
// is the game the song is from, "" when there is none.
func (l *Library) target(song model.SongResult, source, subfolder string) (dir, name string, err error) {
	cfg := l.config.Get()
	var chosen []string
	for _, part := range strings.FieldsFunc(subfolder, func(r rune) bool { return r == '/' || r == '\\' }) {
		// Dot-only segments would leave the library, and sanitize would turn
		// an empty one into a folder named "Unknown".
		if songid.Trim(strings.ReplaceAll(part, ".", " ")) != "" {
			chosen = append(chosen, sanitize(part))
		}
	}
	charter := ""
	if song.Charter != nil {
		charter = *song.Charter
	}
	tpl := foldertmpl.Render(foldertmpl.Song{
		Artist: song.Artist, Title: song.Title, Album: song.Album, Genre: song.Genre, Year: song.Year, Charter: charter, Source: source,
	}, cfg.FolderTemplate)
	dir = filepath.Join(append([]string{cfg.SongsDir, strings.Join(chosen, `\`)}, tpl.Dirs...)...)
	base, err := filepath.Abs(cfg.SongsDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve the Songs folder: %w", err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", fmt.Errorf("resolve the target folder: %w", err)
	}
	if abs != base && !within(abs, base) {
		return "", "", errTargetEscape
	}
	return dir, tpl.Name, nil
}

// songFromIni is song with the metadata of the folder's song.ini, which is what
// the template of a dropped file or a pack needs: song only names the file or
// the whole pack. It reports false without a title.
func songFromIni(folder string, song model.SongResult) (model.SongResult, bool) {
	meta := songmeta.ReadMeta(folder)
	text := func(v *string) string {
		if v == nil {
			return ""
		}
		return songid.StripRichTags(*v)
	}
	title := text(meta.Name)
	if title == "" {
		return song, false
	}
	song.Title = title
	if song.Artist = text(meta.Artist); song.Artist == "" {
		song.Artist = "Unknown artist"
	}
	song.Album, song.Genre = text(meta.Album), text(meta.Genre)
	song.Year = nil
	if meta.Year != nil {
		if m := leadingIntRe.FindStringSubmatch(*meta.Year); m != nil {
			if year, err := strconv.Atoi(m[1]); err == nil {
				song.Year = &year
			}
		}
	}
	song.Charter = nil
	if charter := text(meta.Charter); charter != "" {
		song.Charter = &charter
	}
	return song, true
}

// Install copies the songs found in sourceRoot, an unpacked or converted
// download, into the library and returns where they went. subfolder, if not
// empty, is the chosen folder inside Songs.
func (l *Library) Install(sourceRoot string, song model.SongResult, subfolder string) ([]string, error) {
	folders := findSongFolders(sourceRoot)
	source := ""
	if len(folders) == 1 {
		source = folderSource(folders[0])
	}
	songsDir, name, err := l.target(song, source, subfolder)
	if err != nil {
		return nil, err
	}

	var installed []string
	if len(folders) > 0 {
		installed, err = l.installFolders(sourceRoot, folders, song, subfolder, songsDir, name)
	} else {
		installed, err = l.installSNGs(sourceRoot, song, subfolder)
	}
	if err != nil {
		return nil, err
	}
	l.Invalidate()
	return installed, nil
}

func (l *Library) installFolders(sourceRoot string, folders []string, song model.SongResult, subfolder, songsDir, name string) ([]string, error) {
	single := len(folders) == 1
	fromIni := !single || strings.HasPrefix(song.Key, "local:")
	var installed []string
	for _, folder := range folders {
		dir, folderName := songsDir, name
		if !single {
			parts := strings.FieldsFunc(folder, func(r rune) bool { return r == '/' || r == '\\' })
			last := song.Artist + " - " + song.Title
			if len(parts) > 0 {
				last = parts[len(parts)-1]
			}
			folderName = sanitize(last)
		}
		if meta, ok := songFromIni(folder, song); fromIni && ok {
			var err error
			if dir, folderName, err = l.target(meta, folderSource(folder), subfolder); err != nil {
				return nil, err
			}
			if err := os.MkdirAll(dir, 0o777); err != nil {
				return nil, fmt.Errorf("create the target folder: %w", err)
			}
		}
		dest, err := l.reserveFolder(dir, folderName)
		if err != nil {
			return nil, err
		}
		// A link to a song elsewhere in the content stands for that song.
		if resolved, err := filepath.EvalSymlinks(folder); err == nil {
			if root, err := filepath.EvalSymlinks(sourceRoot); err == nil && (resolved == root || within(resolved, root)) {
				folder = resolved
			}
		}
		if err := copyTree(folder, dest, sourceRoot); err != nil {
			removeFailed(dest)
			return nil, fmt.Errorf("install song: %w", err)
		}
		installed = append(installed, dest)
	}
	return installed, nil
}

// reserveFolder creates a new folder named name, or "name (2)" and so on.
func (l *Library) reserveFolder(dir, name string) (string, error) {
	l.names.Lock()
	defer l.names.Unlock()
	dest := numbered(dir, name, "")
	if err := os.MkdirAll(dest, 0o777); err != nil {
		return "", fmt.Errorf("create song folder: %w", err)
	}
	return dest, nil
}

// installFile copies src to a new file named stem+ext, or "stem (2)ext" and so on.
func (l *Library) installFile(src, dir, stem, ext string) (string, error) {
	l.names.Lock()
	dest := numbered(dir, stem, ext)
	err := os.WriteFile(dest, nil, 0o666) // holds the name
	l.names.Unlock()
	if err != nil {
		return "", fmt.Errorf("install file: %w", err)
	}
	if err := copyFile(src, dest); err != nil {
		if rmErr := os.Remove(dest); rmErr != nil {
			slog.Warn("cannot remove incomplete copy", "path", dest, "error", rmErr)
		}
		return "", fmt.Errorf("install file: %w", err)
	}
	return dest, nil
}

// folderSource is the game named by the song.ini of a song folder.
func folderSource(folder string) string {
	info, _, _ := songmeta.ReadInfo(folder)
	return info.Source
}

// installSNGs installs loose .sng files, which the game reads as they are.
func (l *Library) installSNGs(sourceRoot string, song model.SongResult, subfolder string) ([]string, error) {
	sngs := findSNGFiles(sourceRoot)
	if len(sngs) == 0 {
		return nil, noSongError(sourceRoot)
	}
	var installed []string
	for _, path := range sngs {
		tags, _ := sng.ReadMetadata(path) // failures are logged there
		dir, stem, err := l.target(song, songmeta.GameName(tags["icon"]), subfolder)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dir, 0o777); err != nil {
			return nil, fmt.Errorf("create the target folder: %w", err)
		}
		if len(sngs) > 1 {
			stem = sanitize(trimSNG(filepath.Base(path)))
		}
		dest, err := l.installFile(path, dir, stem, ".sng")
		if err != nil {
			return nil, err
		}
		installed = append(installed, dest)
	}
	return installed, nil
}

// InstallOriginal stores a downloaded file as it is, such as an RB3CON for
// Rock Band 3. It keeps serverName when that says something, else it uses the
// template's chart name with ext.
func (l *Library) InstallOriginal(filePath, serverName, ext string, song model.SongResult, subfolder string) ([]string, error) {
	// There is no song.ini to read, but the catalog may name the game.
	source := ""
	if song.Source != nil {
		source = songmeta.GameName(*song.Source)
	}
	songsDir, name, err := l.target(song, source, subfolder)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(songsDir, 0o777); err != nil {
		return nil, fmt.Errorf("create the target folder: %w", err)
	}
	clean := ""
	if serverName != "" {
		clean = sanitize(serverName)
	}
	stem, fileExt := name, ext
	// "download", "uc" (Google Drive) or a bare ID say nothing.
	if threeLettersRe.MatchString(lastExtRe.ReplaceAllString(clean, "")) && !meaninglessRe.MatchString(clean) {
		m := nameAndExtRe.FindStringSubmatch(clean)
		if stem = m[1]; stem == "" {
			stem = clean
		}
		if fileExt = m[2]; fileExt == "" && strings.HasPrefix(ext, ".") {
			fileExt = ext
		}
	}
	dest, err := l.installFile(filePath, songsDir, stem, fileExt)
	if err != nil {
		return nil, err
	}
	return []string{dest}, nil
}
