package platform

import (
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// DecodeOEM decodes text in the code page of the system's console programs,
// which zip archives use for names that are not marked as UTF-8.
func DecodeOEM(s string) string {
	const codePage = 1 // CP_OEMCP
	if s == "" {
		return s
	}
	in := []byte(s)
	out := make([]uint16, len(in))
	n, err := windows.MultiByteToWideChar(codePage, 0, &in[0], int32(len(in)), &out[0], int32(len(out)))
	if err != nil {
		return s
	}
	return string(utf16.Decode(out[:n]))
}
