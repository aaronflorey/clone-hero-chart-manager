package fetch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"

	cp "github.com/otiai10/copy"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

// ConvertProgress describes a running conversion. Progress is -1: Onyx does not
// say how far it is.
type ConvertProgress struct {
	Progress float64
	Message  string
}

// Converter turns Rock Band and DTXMania songs into Clone Hero folders with the
// Onyx Music Game Toolkit CLI (https://github.com/mtolly/onyx), at the path in
// the settings.
type Converter struct{ settings *config.Store }

// NewConverter returns a converter using the Onyx path in settings.
func NewConverter(settings *config.Store) *Converter { return &Converter{settings} }

// Available reports whether the Onyx binary is there.
func (c *Converter) Available() bool {
	_, err := os.Stat(c.settings.Get().OnyxPath)
	return err == nil
}

// ConvertCon converts one Rock Band package into outDir. onProgress may be nil.
func (c *Converter) ConvertCon(ctx context.Context, inputPath, outDir string, onProgress func(ConvertProgress)) error {
	return c.convert(ctx, inputPath, outDir, false, onProgress)
}

// ConvertDTX converts a DTXMania song into outDir. inputPath is a set.def, which
// imports the whole set with its hardest chart as Expert, or one .dtx or .gda.
// onProgress may be nil.
func (c *Converter) ConvertDTX(ctx context.Context, inputPath, outDir string, onProgress func(ConvertProgress)) error {
	return c.convert(ctx, inputPath, outDir, true, onProgress)
}

var (
	nonASCIIRe  = regexp.MustCompile(`[^\x00-\x7F]`)
	buildStepRe = regexp.MustCompile(`(?i)writing audio|finished`)
)

func (c *Converter) convert(ctx context.Context, inputPath, outDir string, dtx bool, onProgress func(ConvertProgress)) error {
	onyx := c.settings.Get().OnyxPath
	if _, err := os.Stat(onyx); err != nil {
		shown := onyx
		if shown == "" {
			shown = "no path set"
		}
		return fmt.Errorf("Onyx binary not found (%s). Download the Onyx CLI or set the path in Settings.", shown)
	}
	platform.EnsureExecutable(onyx)
	report := func(message string) {
		if onProgress != nil {
			onProgress(ConvertProgress{Progress: -1, Message: message})
		}
	}

	// Onyx creates the project directory itself, so it gets one that does not
	// exist yet.
	work, err := os.MkdirTemp("", "onyx-")
	if err != nil {
		return fmt.Errorf("create conversion directory: %w", err)
	}
	defer removeTemp(work)
	project := filepath.Join(work, "proj")

	// Onyx prints the input path and on Windows crashes on non-ASCII characters
	// in it ("commitBuffer: invalid argument"), which Japanese DTXMania songs
	// often have. Such input is imported from a copy with an ASCII path.
	input := inputPath
	if nonASCIIRe.MatchString(inputPath) {
		stage, err := os.MkdirTemp("", "onyx-in-")
		if err != nil {
			return fmt.Errorf("create conversion directory: %w", err)
		}
		defer removeTemp(stage)
		if dtx {
			// The samples lie next to the chart.
			input = filepath.Join(stage, filepath.Base(inputPath))
			err = cp.Copy(filepath.Dir(inputPath), stage)
		} else {
			ext := path.Ext(filepath.Base(inputPath))
			if ext == "" || ext == filepath.Base(inputPath) {
				ext = ".con"
			}
			input = filepath.Join(stage, "input"+ext)
			err = cp.Copy(inputPath, input)
		}
		if err != nil {
			return fmt.Errorf("copy the input for conversion: %w", err)
		}
	}

	if dtx {
		report("Importing DTX…")
	} else {
		report("Importing CON…")
	}
	if err := runOnyx(ctx, onyx, "import", []string{"import", input, "--to", project}, nil); err != nil {
		return err
	}
	songYml := filepath.Join(project, "song.yml")
	if _, err := os.Stat(songYml); err != nil {
		return errors.New("Onyx import did not create song.yml (possibly an unsupported file)")
	}
	if err := ensurePsTarget(songYml); err != nil {
		return fmt.Errorf("edit song.yml: %w", err)
	}

	report("Generating chart and audio…")
	return runOnyx(ctx, onyx, "build", []string{"build", songYml, "--target", "ps", "--to", outDir}, func(line string, stream platform.Stream) {
		if stream == platform.Stdout && buildStepRe.MatchString(line) {
			units := utf16.Encode([]rune(songid.Trim(line)))
			report(string(utf16.Decode(units[:min(len(units), 80)])))
		}
	})
}

func runOnyx(ctx context.Context, onyx, step string, args []string, onLine func(string, platform.Stream)) error {
	res, err := platform.Run(ctx, onyx, args, onLine)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if res.Code != 0 {
		output := res.Stderr
		if output == "" {
			output = res.Stdout
		}
		return fmt.Errorf("Onyx %s failed (code %d): %s", step, res.Code, output)
	}
	return nil
}

func removeTemp(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		slog.Warn("removing a temporary directory", "path", dir, "error", err)
	}
}

var (
	targetsRe  = regexp.MustCompile(`^targets:[` + songid.SpaceClass + `]*$`)
	topLevelRe = regexp.MustCompile(`^[^` + songid.SpaceClass + `]`)
	psTargetRe = regexp.MustCompile(`^[` + songid.SpaceClass + `]{2}ps:[` + songid.SpaceClass + `]*$`)
)

// ensurePsTarget gives song.yml a Phase Shift target. A CON import already has a
// targets section, a DTXMania import does not and ends inside plans, so simply
// appending the target would break the build.
func ensurePsTarget(songYml string) error {
	data, err := os.ReadFile(songYml)
	if err != nil {
		return err
	}
	content := string(data)
	lines := strings.Split(content, "\n")
	targets := -1
	for i, line := range lines {
		if targetsRe.MatchString(line) {
			targets = i
			break
		}
	}
	if targets == -1 {
		if !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		content += "targets:\n  ps:\n    game: ps\n"
	} else {
		for _, line := range lines[targets+1:] {
			if topLevelRe.MatchString(line) {
				break
			}
			if psTargetRe.MatchString(line) {
				return nil
			}
		}
		lines = append(lines[:targets+1], append([]string{"  ps:", "    game: ps"}, lines[targets+1:]...)...)
		content = strings.Join(lines, "\n")
	}
	return os.WriteFile(songYml, []byte(content), 0o644)
}
