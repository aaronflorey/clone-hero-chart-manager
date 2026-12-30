package library

import (
	"errors"
	"log/slog"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chartlevels"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songmeta"
)

// ReadMeta reads the editable song.ini fields of a song.
func (l *Library) ReadMeta(relItem string) (model.SongMeta, error) {
	abs, err := l.abs(relItem)
	if err != nil {
		return model.SongMeta{}, err
	}
	return songmeta.ReadMeta(abs), nil
}

// WriteMeta writes the given fields to a song's song.ini.
func (l *Library) WriteMeta(relItem string, fields model.SongMeta) error {
	abs, err := l.abs(relItem)
	if err != nil {
		return err
	}
	return songmeta.WriteMeta(abs, fields)
}

// info is the song.ini details of a song, with difficulties only for the
// instruments the chart has notes for: song.ini often lists others too.
func (l *Library) info(abs, rel string) (model.LibSongInfo, bool) {
	info, unrated, ok := songmeta.ReadInfo(abs)
	if !ok {
		return info, false
	}
	info.Rel = rel
	if content, ok := l.levels.Content(abs); ok {
		info.Difficulties = chartlevels.MaskDifficulties(info.Difficulties, content.Insts, unrated)
	}
	return info, true
}

// SongInfo returns the details of those of rels that have a song.ini, in order.
func (l *Library) SongInfo(rels []string) []model.LibSongInfo {
	got := make([]*model.LibSongInfo, len(rels))
	forEach(len(rels), workers, func(i int) {
		abs, err := l.abs(rels[i])
		if err != nil {
			slog.Warn("skipping song", "rel", rels[i], "error", err)
			return
		}
		if info, ok := l.info(abs, rels[i]); ok {
			got[i] = &info
		}
	})
	out := []model.LibSongInfo{}
	for _, info := range got {
		if info != nil {
			out = append(out, *info)
		}
	}
	return out
}

// SongDetail returns the details and album art of a song.
func (l *Library) SongDetail(rel string) (model.SongDetail, error) {
	abs, err := l.abs(rel)
	if err != nil {
		return model.SongDetail{}, err
	}
	detail := model.SongDetail{AlbumArt: songmeta.ReadAlbumArt(abs)}
	if info, ok := l.info(abs, rel); ok {
		detail.Info = &info
	}
	return detail, nil
}

// SongLevels returns the charted difficulties ("emhx") of songs. Songs without
// a readable notes file are left out.
func (l *Library) SongLevels(rels []string) map[string]string {
	levels := make([]*string, len(rels))
	forEach(len(rels), workers, func(i int) {
		abs, err := l.abs(rels[i])
		if err != nil {
			slog.Warn("skipping song", "rel", rels[i], "error", err)
			return
		}
		if content, ok := l.levels.Content(abs); ok {
			levels[i] = &content.Levels
		}
	})
	out := map[string]string{}
	for i, v := range levels {
		if v != nil {
			out[rels[i]] = *v
		}
	}
	return out
}

// AddToPlaylist appends songs to a setlist, creating it if needed.
func (l *Library) AddToPlaylist(name string, relItems []string) (model.PlaylistAddResult, error) {
	var folders []string
	// The game only looks for setlist songs in Songs.
	for _, rel := range relItems {
		if strings.HasPrefix(rel, roots.ExtPrefix) {
			return model.PlaylistAddResult{}, errors.New("Setlists can only contain songs from your Songs folder. Copy the songs there first.")
		}
	}
	for _, rel := range relItems {
		abs, err := l.abs(rel)
		if err != nil {
			return model.PlaylistAddResult{}, err
		}
		folders = append(folders, abs)
	}
	return l.setlists.Add(name, folders)
}
