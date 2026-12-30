package jobs

import (
	"slices"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// snapshot copies a job so that neither side sees the other's changes.
func snapshot(job model.DownloadJob) model.DownloadJob {
	job.Song = cloneSong(job.Song)
	return job
}

func cloneSong(s model.SongResult) model.SongResult {
	d := &s.Difficulties
	for _, tier := range []**int{&d.Guitar, &d.Bass, &d.Drums, &d.Vocals, &d.Keys, &d.ProGuitar, &d.ProBass, &d.ProKeys, &d.GuitarGHL, &d.BassGHL, &d.Band} {
		*tier = clone(*tier)
	}
	s.FileID, s.SongID, s.Year = clone(s.FileID), clone(s.SongID), clone(s.Year)
	s.LengthSeconds, s.AlbumArtURL = clone(s.LengthSeconds), clone(s.AlbumArtURL)
	s.ExpertOnly, s.Levels, s.Charter = clone(s.ExpertOnly), clone(s.Levels), clone(s.Charter)
	s.Source, s.GameFormat, s.GameFormats = clone(s.Source), clone(s.GameFormat), slices.Clone(s.GameFormats)
	s.DownloadURL, s.DownloadPageURL = clone(s.DownloadURL), clone(s.DownloadPageURL)
	s.ExternalURL, s.DriveFolderURL = clone(s.ExternalURL), clone(s.DriveFolderURL)
	s.SizeBytes, s.Downloads, s.UpdatedMs = clone(s.SizeBytes), clone(s.Downloads), clone(s.UpdatedMs)
	return s
}

func clone[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
