package main

import (
	"context"
	"log/slog"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/audio"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/library"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/setlist"
)

// Library manages the song folders.
type Library struct {
	library *library.Library
}

// ListFolders returns the folders directly in Songs.
func (l *Library) ListFolders() []string { return l.library.ListFolders() }

// OwnedKeys returns the keys of the songs the user has.
func (l *Library) OwnedKeys() []string { return l.library.OwnedKeys() }

// OwnedFolders returns the items matching a song.
func (l *Library) OwnedFolders(artist, title string) []string {
	return l.library.OwnedFolders(artist, title)
}

// List returns the content of a folder.
func (l *Library) List(rel string) (model.LibListing, error) { return l.library.List(rel) }

// FolderCounts returns the number of songs in each folder of rel.
func (l *Library) FolderCounts(rel string) (map[string]int, error) {
	return l.library.FolderCounts(rel)
}

// CreateFolder makes a new folder.
func (l *Library) CreateFolder(rel, name string) error { return l.library.CreateFolder(rel, name) }

// Rename renames an item.
func (l *Library) Rename(relItem, newName string) error { return l.library.Rename(relItem, newName) }

// Trash deletes an item as set in Settings.
func (l *Library) Trash(relItem string) error { return l.library.Trash(relItem) }

// UnpackSNG turns a .sng file into a song folder.
func (l *Library) UnpackSNG(ctx context.Context, relItem string) (string, error) {
	return l.library.UnpackSNG(ctx, relItem)
}

// FindBroken returns the broken songs below rel.
func (l *Library) FindBroken(rel string) ([]model.LibEntry, error) { return l.library.FindBroken(rel) }

// FindSongs returns the healthy songs below rel.
func (l *Library) FindSongs(rel string) ([]model.LibEntry, error) { return l.library.FindSongs(rel) }

// SongLevels returns the charted difficulties of songs.
func (l *Library) SongLevels(rels []string) map[string]string { return l.library.SongLevels(rels) }

// ExtraFolders lists the chart folders outside Songs.
func (l *Library) ExtraFolders() []model.ExtraFolderInfo { return l.library.ExtraFolders() }

// AddExtraFolder adds a chart folder outside Songs.
func (l *Library) AddExtraFolder(absPath string) (model.ExtraFolderInfo, error) {
	return l.library.AddExtraFolder(absPath)
}

// RemoveExtraFolder stops showing a chart folder.
func (l *Library) RemoveExtraFolder(id string) error { return l.library.RemoveExtraFolder(id) }

// FindExisting tells which songs are already in the target folder.
func (l *Library) FindExisting(srcRels []string, destRel string) ([]model.ExistingMatch, error) {
	return l.library.FindExisting(srcRels, destRel)
}

// ReplaceBroken swaps a broken song for its installed replacement.
func (l *Library) ReplaceBroken(brokenRel, installAbs string) (string, error) {
	return l.library.ReplaceBroken(brokenRel, installAbs)
}

// MoveOut moves items to a folder outside Songs.
func (l *Library) MoveOut(relItems []string, destAbsDir string) error {
	return l.library.MoveOut(relItems, destAbsDir)
}

// Scan reads every song under a library folder.
func (l *Library) Scan(root string) (model.LibScan, error) { return l.library.Scan(root) }

// Relocate moves items as planned.
func (l *Library) Relocate(moves []model.OrganizeMove) (model.RelocateResult, error) {
	return l.library.Relocate(moves)
}

// RemoveSongs deletes songs and returns the failures.
func (l *Library) RemoveSongs(rels []string) []model.LibBulkFailure {
	return l.library.RemoveSongs(rels)
}

// Move moves an item into another folder.
func (l *Library) Move(src, destDir string) error { return l.library.Move(src, destDir) }

// Copy copies an item into a folder.
func (l *Library) Copy(src, destDir string) error { return l.library.Copy(src, destDir) }

// Open shows a folder in the file manager.
func (l *Library) Open(rel string) {
	if err := l.library.Open(rel); err != nil {
		slog.Warn("open library folder", "rel", rel, "error", err)
	}
}

// Reveal shows an item in its folder.
func (l *Library) Reveal(relItem string) {
	if err := l.library.Reveal(relItem); err != nil {
		slog.Warn("reveal library item", "rel", relItem, "error", err)
	}
}

// ReadMeta reads the editable song.ini fields.
func (l *Library) ReadMeta(relItem string) (model.SongMeta, error) {
	return l.library.ReadMeta(relItem)
}

// WriteMeta writes song.ini fields.
func (l *Library) WriteMeta(relItem string, fields model.SongMeta) error {
	return l.library.WriteMeta(relItem, fields)
}

// SongInfo returns the details of songs.
func (l *Library) SongInfo(rels []string) []model.LibSongInfo { return l.library.SongInfo(rels) }

// SongDetail returns the details and album art of a song.
func (l *Library) SongDetail(rel string) (model.SongDetail, error) { return l.library.SongDetail(rel) }

// AlbumThumbs returns small album art of songs.
func (l *Library) AlbumThumbs(rels []string) map[string]*string { return l.library.AlbumThumbs(rels) }

// AlbumCovers returns larger album art of songs.
func (l *Library) AlbumCovers(rels []string) map[string]*string { return l.library.AlbumCovers(rels) }

// FindDuplicates groups duplicate songs in the scope folders, or in all of Songs.
func (l *Library) FindDuplicates(scope []string) []model.DupGroup {
	return l.library.FindDuplicates(scope)
}

// Setlists manages the game's setlists.
type Setlists struct {
	setlists *setlist.Store
	library  *library.Library
}

// List returns the setlists.
func (s *Setlists) List() []model.PlaylistInfo { return s.setlists.List() }

// Add appends songs to a setlist, creating it if needed.
func (s *Setlists) Add(name string, relItems []string) (model.PlaylistAddResult, error) {
	return s.library.AddToPlaylist(name, relItems)
}

// Delete removes a setlist.
func (s *Setlists) Delete(name string) error { return s.setlists.Delete(name) }

// Rename renames a setlist.
func (s *Setlists) Rename(oldName, newName string) error {
	return s.setlists.Rename(oldName, newName)
}

// Songs lists a setlist against the library.
func (s *Setlists) Songs(name string) ([]model.PlaylistSong, error) { return s.setlists.Songs(name) }

// Remove takes songs out of a setlist.
func (s *Setlists) Remove(name string, hashes []string) error {
	return s.setlists.Remove(name, hashes)
}

// Player supplies the player with queues, audio and loudness.
type Player struct {
	library  *library.Library
	setlists *setlist.Store
	audio    *audio.Service
}

// ListFolder is the queue of a folder.
func (p *Player) ListFolder(rel string) ([]model.PlayerTrack, error) {
	return p.library.SongsUnder(rel)
}

// ListPlaylist is the queue of a setlist.
func (p *Player) ListPlaylist(name string) ([]model.PlayerTrack, error) {
	return p.setlists.Tracks(name)
}

// SongAudio lists the audio of a song folder.
func (p *Player) SongAudio(rel string) model.SongAudio { return p.audio.SongAudio(rel) }

// CachedLoudness returns the stored loudness of a song, or null.
func (p *Player) CachedLoudness(rel string) (*model.Loudness, error) {
	return p.audio.CachedLoudness(rel)
}

// MeasureLoudness measures the loudness of a song and stores it.
func (p *Player) MeasureLoudness(ctx context.Context, rel string) (model.Loudness, error) {
	loudness, err := p.audio.Loudness(ctx, rel)
	if err != nil {
		// The page plays the song as it is and says nothing.
		if ctx.Err() == nil {
			slog.Warn("measure loudness", "rel", rel, "error", err)
		}
		return model.Loudness{}, err
	}
	// The result is good even if it cannot be kept.
	if err := p.audio.StoreLoudness(rel, loudness); err != nil {
		slog.Warn("store loudness", "rel", rel, "error", err)
	}
	return loudness, nil
}
