package library

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/setlist"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songmeta"
)

var tagRe = regexp.MustCompile(`<[^>]*>`)

// existingKey identifies a song folder by its song.ini, else its name.
func existingKey(abs string) string {
	meta := songmeta.ReadMeta(abs)
	name := filepath.Base(abs)
	artist, title := "", name
	if i := strings.Index(name, " - "); i > 0 {
		artist, title = name[:i], name[i+3:]
	}
	if meta.Artist != nil && *meta.Artist != "" {
		artist = *meta.Artist
	}
	if meta.Name != nil && *meta.Name != "" {
		title = *meta.Name
	}
	strip := func(s string) string { return songid.Trim(tagRe.ReplaceAllString(s, "")) }
	return songid.SongKey(strip(artist), songid.TitleWithTwoX(strip(title), name))
}

func isSongDir(abs string) bool {
	names, err := dirNames(abs)
	if err != nil {
		return false
	}
	isSong, _ := inspect(names)
	return isSong
}

type incoming struct {
	rel, abs, key string
}

type present struct {
	name, key, hash string
}

// FindExisting tells which of the songs about to be copied or moved are already
// directly in the target folder, as the same chart or the same song.
func (l *Library) FindExisting(srcRels []string, destRelDir string) ([]model.ExistingMatch, error) {
	out := []model.ExistingMatch{}
	dest, err := l.abs(destRelDir)
	if err != nil {
		return nil, err
	}
	if !exists(dest) {
		return out, nil
	}
	var sources []incoming
	keys, sizes := map[string]bool{}, map[int64]bool{}
	for _, rel := range srcRels {
		abs, err := l.abs(rel)
		if err != nil {
			return nil, err
		}
		if filepath.Dir(abs) == dest || !isSongDir(abs) {
			continue
		}
		s := incoming{rel: rel, abs: abs, key: existingKey(abs)}
		keys[s.key] = true
		if notes, ok := setlist.NotesStat(abs); ok {
			sizes[notes.Size] = true
		}
		sources = append(sources, s)
	}
	if len(sources) == 0 {
		return out, nil
	}
	entries, err := readDir(dest)
	if err != nil {
		return out, nil // nothing to compare with, readDir logged why
	}
	// Hashes are computed only for candidates: same notes size or same name.
	there := make([]present, len(entries))
	forEach(len(entries), workers, func(i int) {
		abs := filepath.Join(dest, entries[i].Name())
		if !isDir(abs) || !isSongDir(abs) {
			return
		}
		p := present{name: entries[i].Name(), key: existingKey(abs)}
		if notes, ok := setlist.NotesStat(abs); keys[p.key] || ok && sizes[notes.Size] {
			p.hash, _ = l.setlists.SongHashCached(abs)
		}
		there[i] = p
	})
	byKey, byHash := map[string]string{}, map[string]string{}
	for _, p := range there {
		if p.name == "" {
			continue
		}
		if _, ok := byKey[p.key]; !ok && keys[p.key] {
			byKey[p.key] = p.name
		}
		if _, ok := byHash[p.hash]; !ok && p.hash != "" {
			byHash[p.hash] = p.name
		}
	}
	for _, s := range sources {
		m := model.ExistingMatch{Rel: s.rel, Name: filepath.Base(s.abs)}
		hash := ""
		if len(byHash) > 0 {
			hash, _ = l.setlists.SongHashCached(s.abs)
		}
		if name, ok := byHash[hash]; ok && hash != "" {
			m.Match, m.Kind = name, model.ExistingIdentical
		} else if name, ok := byKey[s.key]; ok {
			m.Match, m.Kind = name, model.ExistingSameSong
		} else {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}
