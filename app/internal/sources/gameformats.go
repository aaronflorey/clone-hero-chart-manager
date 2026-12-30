package sources

import (
	"regexp"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// RhythmVerse sends `gameformats` as a PHP-serialized list such as
// a:1:{i:0;s:7:"rb3xbox";}, and `file.gameformat` as a plain code. Only the
// string values matter, and they are picked out even of malformed input.
var phpStringRe = regexp.MustCompile(`s:\d+:"([^"]*)"`)

func phpStrings(serialized string) []string {
	var out []string
	for _, m := range phpStringRe.FindAllStringSubmatch(serialized, -1) {
		if m[1] != "" {
			out = append(out, m[1])
		}
	}
	return out
}

// nativeFormats are read by Clone Hero as they are.
var nativeFormats = map[string]bool{
	"clonehero": true, "ch": true, "chart": true, "ps": true, "phaseshift": true, "sng": true, "raw": true,
}

// needsConversion reports whether a format is a Rock Band, Guitar Hero or other
// console package. Unknown formats are tried as native ones.
func needsConversion(format string) bool {
	f := songid.Trim(songid.ToLower(format))
	if nativeFormats[f] {
		return false
	}
	if strings.HasPrefix(f, "rb") || strings.HasPrefix(f, "gh") {
		return true
	}
	for _, part := range []string{"con", "xbox", "ps3", "wii"} {
		if strings.Contains(f, part) {
			return true
		}
	}
	return false
}

// isPS3 reports PS3 content, which is encrypted with per-purchase keys and can
// be neither decrypted nor converted, so results hide it.
func isPS3(format *string) bool {
	return format != nil && strings.Contains(songid.ToLower(*format), "ps3")
}
