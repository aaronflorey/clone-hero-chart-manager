package audio

import (
	"io"
	"os"
	"slices"

	mygoaudio "github.com/auron-labs/mygo/audio"
)

// NewDecoder decodes any audio format a song folder holds. ext is the lower
// case extension of the file.
func NewDecoder(r io.ReadSeeker, ext string) (mygoaudio.Decoder, error) {
	return newDecoder(r, ext)
}

// Stems lists the names of the audio files of a song folder that play at once,
// leaving out the preview clip and the crowd.
func Stems(folder string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && mimeTypes[extension(e.Name())] != "" &&
			!previewName.MatchString(e.Name()) && !excludedStem.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}
