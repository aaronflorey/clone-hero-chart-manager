package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

const (
	onyxVersion = "20251011"
	onyxRelease = "https://github.com/mtolly/onyx/releases/download/" + onyxVersion + "/"
)

// onyxBuild is the download of Onyx for one system.
type onyxBuild struct {
	file, sha256 string
	// binary is the path of the CLI in the unpacked download.
	binary string
}

// The macOS build is for Intel and runs under Rosetta on Apple silicon.
var onyxMac = onyxBuild{
	"onyx-" + onyxVersion + "-macos-x64.zip",
	"fdf113c6a01e4633cbc0d844861b3beceea9d903eb7657c29e24c904b86c2243",
	"onyx-" + onyxVersion + "-macos-x64/Onyx.app/Contents/MacOS/onyx",
}

var onyxBuilds = map[string]onyxBuild{
	"windows/amd64": {
		"onyx-command-line-" + onyxVersion + "-windows-x64.zip",
		"2c9abd7ad8e3972e72f4e9fa723c74fe7fd62182e878718dc658da81a0acee26",
		"onyx-command-line-" + onyxVersion + "-windows-x64/onyx.exe",
	},
	"darwin/amd64": onyxMac,
	"darwin/arm64": onyxMac,
	// There is no command line download for Linux; the AppImage holds the same
	// program.
	"linux/amd64": {
		"onyx-" + onyxVersion + "-linux-x64.AppImage",
		"ae0b91940240486107bed5f4d2fdfe61610b01b14dfb14162f2732a888cadaf9",
		"squashfs-root/usr/bin/onyx",
	},
}

// onyx returns the Onyx CLI: the one set in the settings if it is there, and
// else the one in the tools directory, which is downloaded on first use.
func (c *Converter) onyx(ctx context.Context, report func(string)) (string, error) {
	if set := c.settings.Get().OnyxPath; set != "" {
		if _, err := os.Stat(set); err == nil {
			platform.EnsureExecutable(set)
			return set, nil
		}
	}
	build, ok := onyxBuilds[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return "", errors.New("Onyx, which converts this song, is not available for this system.")
	}

	// One conversion downloads it while the others wait.
	select {
	case c.installing <- struct{}{}:
		defer func() { <-c.installing }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	dir := filepath.Join(c.dir, onyxVersion)
	binary := filepath.Join(dir, filepath.FromSlash(build.binary))
	if _, err := os.Stat(binary); err == nil {
		return binary, nil
	}
	if err := c.install(ctx, build, dir, report); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("Could not download Onyx, which converts this song: %w", err)
	}
	return binary, nil
}

// install downloads and unpacks build into dir. dir only comes to exist when
// that succeeded.
func (c *Converter) install(ctx context.Context, build onyxBuild, dir string, report func(string)) error {
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	// Left behind if the app was killed while installing.
	stale, _ := filepath.Glob(filepath.Join(c.dir, "install-*"))
	for _, path := range stale {
		removeTemp(path)
	}
	tmp, err := os.MkdirTemp(c.dir, "install-")
	if err != nil {
		return err
	}
	defer removeTemp(tmp)

	const message = "Downloading Onyx (first use only)…"
	report(message)
	archive := filepath.Join(tmp, build.file)
	lastPercent := 0
	if _, err := c.download.DownloadTo(ctx, onyxRelease+build.file, archive, func(p Progress) {
		if percent := int(p.Progress * 100); percent > lastPercent {
			lastPercent = percent
			report(fmt.Sprintf("%s %d%%", message, percent))
		}
	}); err != nil {
		return err
	}
	if err := verify(archive, build.sha256); err != nil {
		return err
	}

	report("Unpacking Onyx…")
	unpacked := filepath.Join(tmp, "onyx")
	if strings.HasSuffix(build.file, ".zip") {
		if _, err := Extract(ctx, archive, unpacked); err != nil {
			return err
		}
	} else if err := extractAppImage(ctx, archive, unpacked); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(unpacked, filepath.FromSlash(build.binary))); err != nil {
		return err
	}
	// What is left of a removed or damaged installation.
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Rename(unpacked, dir); err != nil {
		return err
	}
	slog.Info("installed Onyx", "path", dir)
	return nil
}

func verify(path, want string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return err
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != want {
		slog.Warn("checksum mismatch", "path", path, "got", got, "want", want)
		return errors.New("the file is damaged or was altered (checksum mismatch)")
	}
	return nil
}

// extractAppImage lets the AppImage unpack itself into dir, which needs no FUSE.
func extractAppImage(ctx context.Context, appImage, dir string) error {
	if err := os.Chmod(appImage, 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	cmd := exec.CommandContext(ctx, appImage, "--appimage-extract")
	cmd.Dir = dir
	cmd.Env = platform.CleanChildEnv()
	// The list of extracted files is long and of no use.
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("unpack the AppImage: %w: %.500s", err, stderr.String())
	}
	return nil
}
