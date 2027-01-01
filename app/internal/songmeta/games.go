package songmeta

import "strings"

// gameNames maps the song.ini "icon" ids of games and setlists, as listed by
// github.com/YARC-Official/OpenSource, to their names. DLC ids share the name
// of their game, and subtitles are left off to keep folder names short.
var gameNames = func() map[string]string {
	out := map[string]string{}
	for name, ids := range map[string]string{
		"Guitar Hero":                      "gh gh1",
		"Guitar Hero Deluxe":               "ghdx gh1dx",
		"Guitar Hero II":                   "gh2 gh2dlc",
		"Guitar Hero II Deluxe":            "gh2dx gh2dxdlc gh2dxcustoms",
		"Guitar Hero Encore Rocks the 80s": "gh80s",
		"Guitar Hero Encore Deluxe":        "gh80sdx",
		"Guitar Hero III":                  "gh3 gh3dlc",
		"Guitar Hero On Tour":              "ghot",
		"Guitar Hero Aerosmith":            "gha",
		"Guitar Hero World Tour":           "ghwt ghwtdlc",
		"Guitar Hero Metallica":            "ghm ghmdlc",
		"Guitar Hero Warriors of Rock":     "ghwor ghwordlc",
		"Guitar Hero Van Halen":            "ghvh",
		"Guitar Hero Smash Hits":           "ghsh",
		"Guitar Hero 5":                    "gh5 gh5dlc",
		"Guitar Hero On Tour Decades":      "ghotd",
		"Guitar Hero On Tour Modern Hits":  "ghotmh",
		"Band Hero":                        "bandhero bh",
		"Band Hero 2":                      "bandhero2 bh2",
		"Guitar Hero Live":                 "ghl",
		"Guitar Hero TV":                   "ghtv",
		"Rock Band":                        "rb1 rb1dlc rb1_dlc",
		"Rock Band 2":                      "rb2 rb2_real rb2dlc rb2_dlc",
		"Rock Band 3":                      "rb3 rb3dlc rb3_dlc",
		"Rock Band 4":                      "rb4 rb4dlc rb4_dlc",
		"Rock Band Rivals":                 "rbr rb4_rivals",
		"The Beatles Rock Band":            "tbrb beatles tbrbdlc beatles_dlc",
		"AC DC Live Rock Band Track Pack":  "rbacdc rbtp_acdc",
		"Lego Rock Band":                   "lrb lego",
		"Rock Band Network":                "rbn rbn_lost ugc_lost",
		"Rock Band Network 1.0":            "rbn1 ugc ugc1 ugc1_lost rbn1_lost",
		"Rock Band Network 2.0":            "rbn2 ugc_plus ugc2 ugc2_lost rbn2_lost",
		"Rock Band Blitz":                  "rb_blitz rbb blitz",
		"Green Day Rock Band":              "gdrb greenday gdrbdlc gdrbp gdrb_plus",
		"YARG Setlist 1":                   "yarg",
		"YARG Setlist 2":                   "yarg2",
		"YARG DLC":                         "yargdlc",
		"YARN":                             "yarn",
	} {
		for _, id := range strings.Fields(ids) {
			out[id] = name
		}
	}
	return out
}()

// GameName is the game a song.ini "icon" id stands for, or "" for charter
// icons, custom icons and no icon.
func GameName(icon string) string {
	return gameNames[strings.ToLower(icon)]
}
