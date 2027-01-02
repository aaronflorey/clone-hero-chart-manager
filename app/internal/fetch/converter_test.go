package fetch_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/fetch"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// converter returns a converter whose Onyx is the given shell script.
func converter(t *testing.T, script string) *fetch.Converter {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for Onyx is a shell script")
	}
	onyx := write(t, filepath.Join(t.TempDir(), "onyx"), []byte("#!/bin/sh\n"+script))
	store := config.New(t.TempDir(), nil)
	if _, err := store.Update(func(c *model.AppConfig) { c.OnyxPath = onyx }); err != nil {
		t.Fatal(err)
	}
	return fetch.NewConverter(store, nil, t.TempDir())
}

// fakeOnyx imports by writing the given song.yml and builds by copying it and
// the path it imported from into the output.
func fakeOnyx(songYml string) string {
	return `if [ "$1" = import ]; then
	mkdir "$4" && printf '` + songYml + `' > "$4/song.yml" && echo "$2" > "$4/from"
else
	mkdir "$6" && cp "$2" "$6/song.yml" && cp "$(dirname "$2")/from" "$6/from"
	echo "  Writing audio  "
fi`
}

func TestConvert(t *testing.T) {
	for _, test := range []struct{ name, songYml, want string }{
		{"no targets", `plans:\n  a: 1`, "plans:\n  a: 1\ntargets:\n  ps:\n    game: ps\n"},
		{"other target", `targets:\n  rb3:\n    game: rb3\n`, "targets:\n  ps:\n    game: ps\n  rb3:\n    game: rb3\n"},
		{"already there", `targets:\n  ps:\n    game: ps\n`, "targets:\n  ps:\n    game: ps\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// A non-ASCII path is imported from an ASCII copy.
			input := write(t, filepath.Join(t.TempDir(), "曲", "set.def"), []byte("x"))
			out := filepath.Join(t.TempDir(), "out")
			var messages []string
			err := converter(t, fakeOnyx(test.songYml)).ConvertDTX(context.Background(), input, out, func(p fetch.ConvertProgress) {
				messages = append(messages, p.Message)
			})
			if err != nil {
				t.Fatal(err)
			}
			got := tree(t, out)
			if got["song.yml"] != test.want {
				t.Errorf("song.yml = %q", got["song.yml"])
			}
			from := strings.TrimSpace(got["from"])
			if from == input || filepath.Base(from) != "set.def" {
				t.Errorf("imported from %q", from)
			}
			if _, err := os.Stat(from); !os.IsNotExist(err) {
				t.Errorf("the copy is still there: %v", err)
			}
			if want := []string{"Importing DTX…", "Generating chart and audio…", "Writing audio"}; !slices.Equal(messages, want) {
				t.Errorf("messages %q", messages)
			}
		})
	}
}

func TestConvertFailures(t *testing.T) {
	ctx := context.Background()
	err := converter(t, `echo bad input >&2; exit 3`).ConvertCon(ctx, "a.con", t.TempDir(), nil)
	if err == nil || err.Error() != "Onyx import failed (code 3): bad input\n" {
		t.Errorf("failed import: %v", err)
	}

	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if err := converter(t, `exec sleep 30`).ConvertCon(ctx, "a.con", t.TempDir(), nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("canceled: %v", err)
	}
}

// altered serves something else than the pinned Onyx download.
type altered struct{}

func (altered) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("not Onyx")), Request: req}, nil
}

func TestConvertRejectsAlteredDownload(t *testing.T) {
	dir := t.TempDir()
	converter := fetch.NewConverter(config.New(t.TempDir(), nil), fetch.NewDownloader(altered{}), dir)
	err := converter.ConvertCon(context.Background(), "a.con", t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Errorf("got %v", err)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v %v", left, err)
	}
}
