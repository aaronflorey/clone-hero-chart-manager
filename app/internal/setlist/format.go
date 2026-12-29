package setlist

import (
	"bytes"
	"encoding/binary"

	"golang.org/x/text/encoding/unicode"
)

// The .setlist format, verified byte by byte against a file written by Clone
// Hero 1.1.0:
//
//	header   EA EC 33 01
//	count    uint32 little endian
//	per song 0x20, 32 bytes uppercase hex MD5 of notes.chart/notes.mid,
//	         speed in percent (ONE byte, 100 by default), 0x00
//
// The community tool ExternalSetlistCreator writes the speed as 4 bytes, which
// is wrong.

var magic = []byte{0xea, 0xec, 0x33, 0x01}

const hashLen = 32

// Entry is one song of a setlist.
type Entry struct {
	Hash string
	// Speed is in percent, 100 is normal.
	Speed byte
}

// Encode writes entries the way Clone Hero does.
func Encode(entries []Entry) []byte {
	out := binary.LittleEndian.AppendUint32(bytes.Clone(magic), uint32(len(entries)))
	for _, e := range entries {
		out = append(append(out, 0x20), e.Hash...)
		out = append(out, e.Speed, 0x00)
	}
	return out
}

// Decode reads a setlist, keeping the speed of each song. Anything that is not
// a setlist has no entries.
func Decode(data []byte) []Entry {
	var out []Entry
	if len(data) < 8 || !bytes.HasPrefix(data, magic) {
		return out
	}
	for data = data[8:]; len(data) >= 1+hashLen+2 && data[0] == 0x20; data = data[1+hashLen+2:] {
		// The decoder replaces invalid bytes and never fails; the UI needs
		// valid text.
		hash, _ := unicode.UTF8.NewDecoder().Bytes(data[1 : 1+hashLen])
		out = append(out, Entry{Hash: string(hash), Speed: data[1+hashLen]})
	}
	return out
}
