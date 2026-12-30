// Package sources talks to the services songs come from: the RhythmVerse and
// Chorus Encore chart databases, Spotify playlists and audio preview services.
package sources

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// The services send loosely typed JSON (numbers as strings, empty arrays for
// empty objects), and the UI and the stored catalog expect it to be read with
// JavaScript's conversion rules.

// object is a JSON object that remembers the order of its names.
type object struct {
	names  []string
	fields map[string]any
}

func (o object) get(name string) any { return o.fields[name] }

// asObject returns v's fields, or an empty object if v is not an object.
func asObject(v any) object {
	o, _ := v.(object)
	return o
}

// orderedNames lists the names as JavaScript enumerates them: array indexes in
// numeric order, then the rest in the order received.
func (o object) orderedNames() []string {
	index := func(s string) (uint64, bool) {
		n, err := strconv.ParseUint(s, 10, 32)
		return n, err == nil && n < math.MaxUint32 && strconv.FormatUint(n, 10) == s
	}
	out := slices.Clone(o.names)
	slices.SortStableFunc(out, func(a, b string) int {
		x, xok := index(a)
		y, yok := index(b)
		switch {
		case xok && yok:
			return int(int64(x) - int64(y))
		case xok:
			return -1
		case yok:
			return 1
		}
		return 0
	})
	return out
}

// values returns the elements of an array or the member values of an object.
func values(v any) ([]any, bool) {
	switch v := v.(type) {
	case []any:
		return v, true
	case object:
		out := make([]any, 0, len(v.names))
		for _, name := range v.orderedNames() {
			out = append(out, v.fields[name])
		}
		return out, true
	}
	return nil, false
}

// decodeJSON parses a document into nil, bool, float64, string, []any and object.
func decodeJSON(data []byte) (any, error) {
	if !json.Valid(data) {
		return nil, errors.New("invalid JSON")
	}
	return decodeValue(json.NewDecoder(bytes.NewReader(data)))
}

func decodeValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('['):
		list := []any{}
		for dec.More() {
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err = dec.Token()
		return list, err
	case json.Delim('{'):
		o := object{fields: map[string]any{}}
		for dec.More() {
			name, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			key := name.(string)
			if _, seen := o.fields[key]; !seen {
				o.names = append(o.names, key)
			}
			o.fields[key] = v
		}
		_, err = dec.Token()
		return o, err
	}
	return token, nil
}

// truthy is JavaScript's boolean conversion.
func truthy(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v != ""
	}
	return true
}

// firstTruthy is a || b || …, or nil when none is truthy.
func firstTruthy(vs ...any) any {
	for _, v := range vs {
		if truthy(v) {
			return v
		}
	}
	return nil
}

// coalesce is a ?? b ?? ….
func coalesce(vs ...any) any {
	for _, v := range vs {
		if v != nil {
			return v
		}
	}
	return nil
}

// text is JavaScript's String().
func text(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(v)
	case float64:
		if a := math.Abs(v); a != 0 && (a >= 1e21 || a < 1e-6) {
			return strconv.FormatFloat(v, 'g', -1, 64)
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case string:
		return v
	case []any:
		parts := make([]string, len(v))
		for i, e := range v {
			if e != nil {
				parts[i] = text(e)
			}
		}
		return strings.Join(parts, ",")
	}
	return "[object Object]"
}

// textOr is String(v ?? fallback).
func textOr(v any, fallback string) string {
	if v == nil {
		return fallback
	}
	return text(v)
}

// optionalText is String(v) for a truthy v and nil otherwise.
func optionalText(v any) *string {
	if !truthy(v) {
		return nil
	}
	return new(text(v))
}

var (
	decimalRe = regexp.MustCompile(`^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?$`)
	radixRe   = regexp.MustCompile(`^0(?:[xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)
	leadIntRe = regexp.MustCompile(`^[+-]?\d+`)
)

// number is JavaScript's Number(v), reporting false for a missing, empty or
// non-finite value.
func number(v any) (float64, bool) {
	switch v := v.(type) {
	case float64:
		return v, true
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	case string:
		if v == "" {
			return 0, false
		}
		s := songid.Trim(v)
		switch {
		case s == "":
			return 0, true
		case radixRe.MatchString(s):
			n, err := strconv.ParseUint(s, 0, 64)
			return float64(n), err == nil
		case decimalRe.MatchString(s):
			n, err := strconv.ParseFloat(s, 64)
			return n, err == nil
		}
	}
	return 0, false
}

func optionalNumber(v any) *float64 {
	if n, ok := number(v); ok {
		return &n
	}
	return nil
}

func optionalInt(v any) *int {
	if n, ok := number(v); ok {
		return new(int(n))
	}
	return nil
}

// leadingInt is JavaScript's parseInt(s, 10).
func leadingInt(s string) (int, bool) {
	m := leadIntRe.FindString(songid.Trim(s))
	if m == "" {
		return 0, false
	}
	// Out of range digits saturate, which callers treat like any large number.
	n, _ := strconv.Atoi(m)
	return n, true
}

var isoDateRe = regexp.MustCompile(`^(\d{4})(?:-(\d\d)(?:-(\d\d))?)?(?:T(\d\d):(\d\d)(?::(\d\d)(?:\.(\d+))?)?)?(Z|[+-]\d\d:\d\d)?$`)

// dateMillis is JavaScript's Date.parse for ISO 8601 dates, in ms since the
// epoch. Days past the end of a month roll over, as they do there.
func dateMillis(s string) (int64, bool) {
	m := isoDateRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	part := func(i, fallback int) int {
		if m[i] == "" {
			return fallback
		}
		n, _ := strconv.Atoi(m[i])
		return n
	}
	month, day := part(2, 1), part(3, 1)
	hour, minute, second := part(4, 0), part(5, 0), part(6, 0)
	millis := 0
	if m[7] != "" {
		millis, _ = strconv.Atoi((m[7] + "00")[:3])
	}
	if month < 1 || month > 12 || day < 1 || day > 31 || minute > 59 || second > 59 ||
		hour > 24 || hour == 24 && (minute|second|millis) != 0 {
		return 0, false
	}
	// A date with a time but no zone is local; a bare date is UTC.
	zone := time.UTC
	switch {
	case len(m[8]) == 6:
		h, _ := strconv.Atoi(m[8][1:3])
		mins, _ := strconv.Atoi(m[8][4:])
		offset := h*3600 + mins*60
		if m[8][0] == '-' {
			offset = -offset
		}
		zone = time.FixedZone("", offset)
	case m[8] == "" && m[4] != "":
		zone = time.Local
	}
	return time.Date(part(1, 0), time.Month(month), day, hour, minute, second, millis*int(time.Millisecond), zone).UnixMilli(), true
}
