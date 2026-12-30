// Package sevenziptest locates a 7-Zip for tests.
package sevenziptest

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

// Find returns a folder holding 7-Zip under the name the app expects, or "" if
// there is none. It looks at the one fetched for packaging, two levels above the
// package under test, and then in PATH.
func Find(t testing.TB) string {
	t.Helper()
	name := platform.SevenZipBinaryName()
	target := runtime.GOOS
	if !platform.IsMac {
		target += "-" + runtime.GOARCH
	}
	fetched, err := filepath.Abs(filepath.Join("..", "..", "resources", target, "7zip"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fetched, name)); err == nil {
		return fetched
	}
	for _, candidate := range []string{name, "7zz", "7z"} {
		tool, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		if filepath.Base(tool) == name {
			return filepath.Dir(tool)
		}
		dir := t.TempDir()
		if err := os.Symlink(tool, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	return ""
}
