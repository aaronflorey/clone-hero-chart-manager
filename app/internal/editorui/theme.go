package editorui

import (
	"regexp"

	s "github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/chart"
)

// The colors of the app's page, so that the editor looks part of it.
var (
	colorPage    = s.Hex("#0e0e10")
	colorSide    = s.Hex("#121214")
	colorContent = s.Hex("#161719")
	colorRow     = s.Hex("#1a1b1e")
	colorBorder  = s.Hex("#2b2c31")
	colorStrong  = s.Hex("#4c4d55")
	colorText    = s.Hex("#eaeaee")
	colorDim     = s.Hex("#a3a3ab")
	colorAccent  = s.Hex("#2dd6c0")
	colorWarn    = s.Hex("#f5a524")

	colorGreen  = s.Hex("#3ecf5a")
	colorRed    = s.Hex("#ff5b5b")
	colorYellow = s.Hex("#f5d442")
	colorBlue   = s.Hex("#4a90e2")
	colorOrange = s.Hex("#ff9a3c")
	colorPurple = s.Hex("#c060f0")
	colorWhite  = s.Hex("#f4f4f8")
	colorStar   = s.Hex("#35e0ff")
	colorSolo   = s.Hex("#8a7cff")
)

func theme() *ui.Theme {
	t := *ui.DarkTheme()
	t.Background = colorPage
	t.Surface = s.Hex("#232428")
	t.SurfaceHover = s.Hex("#303137")
	t.Border = colorBorder
	t.Text = colorText
	t.TextMuted = colorDim
	t.Accent = s.Hex("#1f9e8f")
	return &t
}

// tags are the rich text the games allow in names and lyrics.
var tags = regexp.MustCompile(`(?i)</?(align|alpha|b|color|cspace|font|i|indent|line-height|line-indent|link|lowercase|margin|mark|mspace|nobr|noparse|page|pos|rotate|s|size|smallcaps|space|sprite|strikethrough|style|sub|sup|u|uppercase|voffset|width|material|gradient)(=[^>]*)?/?>`)

// plain is a text without its rich text tags.
func plain(s string) string { return tags.ReplaceAllString(s, "") }

// lane is how one lane of an instrument looks.
type lane struct {
	lane  int
	name  string
	color s.Color
}

// lanes lists the lanes of an instrument as the grid shows them, top down.
func lanes(i chart.Instrument, fiveLane bool) []lane {
	switch {
	case i == chart.Vocals:
		out := make([]lane, 0, 49)
		for pitch := 84; pitch >= 36; pitch-- {
			name := ""
			if pitch%12 == 0 {
				name = "C" + string(rune('0'+pitch/12-1))
			}
			out = append(out, lane{pitch, name, colorAccent})
		}
		return out
	case i == chart.Drums:
		out := []lane{{1, "Snare", colorRed}, {2, "Yellow", colorYellow}, {3, "Blue", colorBlue}}
		if fiveLane {
			out = append(out, lane{4, "Orange", colorOrange}, lane{5, "Green", colorGreen})
		} else {
			out = append(out, lane{4, "Green", colorGreen})
		}
		return append(out, lane{chart.LaneKick, "Kick", colorOrange})
	case i.GHL():
		return []lane{
			{0, "White 1", colorWhite},
			{1, "White 2", colorWhite},
			{2, "White 3", colorWhite},
			{3, "Black 1", colorStrong},
			{4, "Black 2", colorStrong},
			{5, "Black 3", colorStrong},
			{chart.LaneOpen, "Open", colorPurple},
		}
	}
	return []lane{
		{0, "Green", colorGreen},
		{1, "Red", colorRed},
		{2, "Yellow", colorYellow},
		{3, "Blue", colorBlue},
		{4, "Orange", colorOrange},
		{chart.LaneOpen, "Open", colorPurple},
	}
}
