package library

import (
	"cmp"
	"io/fs"
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/setlist"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songmeta"
)

var (
	backgroundRe = regexp.MustCompile(`^(background[0-9]*\.(png|jpg|jpeg)|bg\.png)$`)
	highwayRe    = regexp.MustCompile(`^highway\.(png|jpg|jpeg)$`)
	videoRe      = regexp.MustCompile(`\.(mp4|webm|avi|m4v|mpe?g)$`)
	albumArtRe   = regexp.MustCompile(`^album\.(png|jpg|jpeg|webp)$`)
	// Instrument stems; "song", "preview" and "crowd" are not parts.
	stemRe = regexp.MustCompile(`^(guitar|guitar_1|guitar_2|bass|rhythm|drums|drums_1|drums_2|drums_3|drums_4|vocals|vocals_1|vocals_2|keys)\.(ogg|opus|mp3|wav)$`)
)

func extras(entries []fs.DirEntry) model.DupExtras {
	var x model.DupExtras
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		switch n := songid.ToLower(e.Name()); {
		case backgroundRe.MatchString(n):
			x.Background = true
		case highwayRe.MatchString(n):
			x.Highway = true
		case videoRe.MatchString(n):
			x.Video = true
		case albumArtRe.MatchString(n):
			x.AlbumArt = true
		case stemRe.MatchString(n):
			x.Stems = true
		}
	}
	return x
}

type dupCandidate struct {
	abs  string
	song model.DupSong
}

// songFolders are the song folders at or below the scan roots, each once.
func songFolders(scanRoots []string) (folders []string, listings [][]fs.DirEntry) {
	seen := map[string]bool{}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > installDepth {
			return
		}
		entries, err := readDir(dir)
		if err != nil {
			return
		}
		if hasMarkerFile(entries) {
			// Overlapping scopes would otherwise pair a song with itself.
			if !seen[dir] {
				seen[dir] = true
				folders, listings = append(folders, dir), append(listings, entries)
			}
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				walk(filepath.Join(dir, e.Name()), depth+1)
			}
		}
	}
	for _, root := range scanRoots {
		walk(root, 0)
	}
	return folders, listings
}

// FindDuplicates groups byte-identical charts and versions of the same song.
// scope limits the search to those folders; empty means all of Songs.
func (l *Library) FindDuplicates(scope []string) []model.DupGroup {
	var scanRoots []string
	for _, rel := range scope {
		abs, err := l.abs(rel)
		if err != nil {
			slog.Warn("skipping duplicate search folder", "rel", rel, "error", err)
			continue
		}
		scanRoots = append(scanRoots, abs)
	}
	if len(scanRoots) == 0 {
		scanRoots = []string{l.roots.SongsRoot()}
	}
	folders, listings := songFolders(scanRoots)
	found := make([]*dupCandidate, len(folders))
	forEach(len(folders), workers, func(i int) {
		dir := folders[i]
		meta := songmeta.ReadMeta(dir)
		artist, title := splitName(filepath.Base(dir))
		value := func(v *string, fallback string) string {
			if v == nil || *v == "" {
				return songid.Trim(fallback)
			}
			return songid.Trim(*v)
		}
		// Color tags stay for the UI; only the key below drops them.
		song := model.DupSong{
			Rel: l.rel(dir), Name: filepath.Base(dir),
			Artist: value(meta.Artist, artist), Title: value(meta.Name, title),
			Charter: value(meta.Charter, ""), Extras: extras(listings[i]),
		}
		if song.Title != "" {
			found[i] = &dupCandidate{abs: dir, song: song}
		}
	})

	var keys []string
	byTitle := map[string][]*dupCandidate{}
	for _, c := range found {
		if c == nil {
			continue
		}
		key := songid.SongKey(songid.StripRichTags(c.song.Artist), songid.TitleWithTwoX(songid.StripRichTags(c.song.Title), c.song.Name))
		if _, ok := byTitle[key]; !ok {
			keys = append(keys, key)
		}
		byTitle[key] = append(byTitle[key], c)
	}

	groups := []model.DupGroup{}
	for _, key := range keys {
		if same := byTitle[key]; len(same) > 1 {
			groups = append(groups, groupVersions(l.setlists, same)...)
		}
	}
	order := collator()
	slices.SortStableFunc(groups, func(a, b model.DupGroup) int {
		// "identical" sorts before "same-song".
		return cmp.Or(cmp.Compare(a.Reason, b.Reason), order.CompareString(a.Songs[0].Title, b.Songs[0].Title))
	})
	return groups
}

// groupVersions splits songs with one name into identical charts and, if there
// is more than one version, the whole set.
func groupVersions(store *setlist.Store, same []*dupCandidate) []model.DupGroup {
	// Only these are hashed, as hashing reads the whole notes file.
	hashes := make([]string, len(same))
	forEach(len(same), 8, func(i int) { hashes[i], _ = store.SongHashCached(same[i].abs) })

	var order []string
	byHash := map[string][]model.DupSong{}
	all := make([]model.DupSong, len(same))
	distinct := map[string]bool{}
	for i, c := range same {
		all[i] = c.song
		h := hashes[i]
		if h == "" {
			distinct["null:"+c.song.Rel] = true
			continue
		}
		distinct[h] = true
		if _, ok := byHash[h]; !ok {
			order = append(order, h)
		}
		byHash[h] = append(byHash[h], c.song)
	}
	var groups []model.DupGroup
	for _, h := range order {
		if len(byHash[h]) > 1 {
			groups = append(groups, model.DupGroup{Reason: model.DupIdentical, Songs: byHash[h]})
		}
	}
	if len(distinct) > 1 {
		groups = append(groups, model.DupGroup{Reason: model.DupSameSong, Songs: all})
	}
	return groups
}
