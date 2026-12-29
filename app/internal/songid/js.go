package songid

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// The UI computes the same keys and names in JavaScript, so whitespace and case
// follow JavaScript's rules, which differ from those of regexp and strings.

// SpaceClass is the regexp character class body of JavaScript's \s.
const SpaceClass = `\t\n\v\f\r\x{2028}\x{2029}\x{feff}\p{Zs}`

// Trim is JavaScript's String.prototype.trim.
func Trim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', '\u2028', '\u2029', '\ufeff':
			return true
		}
		return unicode.Is(unicode.Zs, r)
	})
}

// ToLower is JavaScript's String.prototype.toLowerCase. Unlike strings.ToLower
// it keeps the dot of "İ" and ends words with the final sigma.
func ToLower(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range s {
		switch {
		case r == 'İ':
			b.WriteString("i\u0307")
		case r == 'Σ' && casedBefore(s[:i]) && !casedAfter(s[i+utf8.RuneLen(r):]):
			b.WriteRune('ς')
		case r == 'Σ':
			b.WriteRune('σ')
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// casedBefore and casedAfter look for a cased letter next to a position,
// skipping what Unicode's Final_Sigma condition ignores.
func casedBefore(s string) bool {
	for s != "" {
		r, n := utf8.DecodeLastRuneInString(s)
		if !caseIgnorable(r) {
			return cased(r)
		}
		s = s[:len(s)-n]
	}
	return false
}

func casedAfter(s string) bool {
	for _, r := range s {
		if !caseIgnorable(r) {
			return cased(r)
		}
	}
	return false
}

func cased(r rune) bool {
	return unicode.In(r, unicode.Lu, unicode.Ll, unicode.Lt, unicode.Other_Uppercase, unicode.Other_Lowercase)
}

func caseIgnorable(r rune) bool {
	// The punctuation is Unicode's MidLetter, MidNumLet and Single_Quote.
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk) ||
		strings.ContainsRune("'.:\u00b7\u0387\u055f\u05f4\u2018\u2019\u2024\u2027\ufe13\ufe52\ufe55\uff07\uff0e\uff1a", r)
}

// FoldASCII turns a lowercase ASCII word into a pattern matching it in any
// case. The (?i) flag would also let "s" match "ſ" and "k" match the Kelvin sign.
func FoldASCII(word string) string {
	var b strings.Builder
	for _, r := range word {
		if r >= 'a' && r <= 'z' {
			b.WriteString("[" + string(r) + string(unicode.ToUpper(r)) + "]")
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
