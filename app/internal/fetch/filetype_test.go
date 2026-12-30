package fetch_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/fetch"
)

func TestFindFiles(t *testing.T) {
	root := t.TempDir()
	at := func(name, data string) string { return write(t, filepath.Join(root, name), []byte(data)) }
	con := at("b/song", "LIVE....")
	named := at("a/x.RB3CON", "")
	zipped := at("a/noext", "PK\x03\x04")
	chart := at("c/two.gda", "x")
	at("c/zz.dtx", "x")
	at("a/set.def", "")

	ctx := context.Background()
	check := func(name string, got []string, err error, want ...string) {
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: got %v, %v; want %v", name, got, err, want)
		}
	}
	got, err := fetch.FindConFiles(ctx, root)
	check("CON", got, err, named, con)
	got, err = fetch.FindConFiles(ctx, con)
	check("single CON", got, err, con)
	got, err = fetch.FindArchiveFiles(ctx, root)
	check("archives", got, err, zipped)
	// One chart per directory, unless there is a set.def with content.
	got, err = fetch.FindDTXEntries(ctx, root)
	check("charts", got, err, chart)
	setDef := at("c/SET.def", "x")
	got, err = fetch.FindDTXEntries(ctx, root)
	check("set.def", got, err, setDef)
}
