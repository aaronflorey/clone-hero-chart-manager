//go:build !windows

package platform

import "golang.org/x/text/encoding/charmap"

// DecodeOEM decodes text in code page 437, which zip archives use for names
// that are not marked as UTF-8.
func DecodeOEM(s string) string {
	decoded, err := charmap.CodePage437.NewDecoder().String(s)
	if err != nil {
		return s
	}
	return decoded
}
