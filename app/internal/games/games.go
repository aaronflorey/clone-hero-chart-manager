// Package games finds the installed rhythm games (Clone Hero and YARG), tells
// which one is running, and launches or focuses it.
package games

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"github.com/natefinch/atomic"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

// Games is safe for concurrent use.
type Games struct {
	config *config.Store
	// pathsFile remembers where games were last seen running.
	pathsFile string

	mu         sync.Mutex
	remembered map[model.Game]string // what is known to be in pathsFile

	osState
}

// New uses the manual game paths of cfg and keeps game-paths.json in dataDir.
func New(cfg *config.Store, dataDir string) *Games {
	return &Games{
		config:     cfg,
		pathsFile:  filepath.Join(dataDir, "game-paths.json"),
		remembered: map[model.Game]string{},
	}
}

// Running returns the game that is running, or nil. Clone Hero wins when both
// are.
func (g *Games) Running(ctx context.Context) *model.Game {
	game := g.running(ctx)
	if game == "" {
		return nil
	}
	return &game
}

// CHExeStatus tells where Clone Hero is.
func (g *Games) CHExeStatus() model.ExeStatus {
	cfg := g.config.Get()
	return exeStatus(cfg.CHExePath, func() string { return g.detectCH(cfg.SongsDir) })
}

// YARGExeStatus tells where YARG is.
func (g *Games) YARGExeStatus() model.ExeStatus {
	cfg := g.config.Get()
	return exeStatus(cfg.YARGExePath, g.detectYARG)
}

// Redetect looks for a game again, ignoring the manual path. It returns nil if
// the game is not found. Any game other than YARG means Clone Hero.
func (g *Games) Redetect(game model.Game) *string {
	g.forgetInstalls()
	var path string
	if game == model.GameYARG {
		path = g.detectYARG()
	} else {
		path = g.detectCH(g.config.Get().SongsDir)
	}
	if path == "" {
		return nil
	}
	return &path
}

func exeStatus(manual string, detect func() string) model.ExeStatus {
	if manual != "" && exists(manual) {
		return model.ExeStatus{Path: &manual}
	}
	if path := detect(); path != "" {
		return model.ExeStatus{Path: &path, AutoDetected: true}
	}
	return model.ExeStatus{}
}

// BringToFront focuses the running game. With none running it launches prefer,
// Clone Hero unless that is YARG. prefer may be empty.
func (g *Games) BringToFront(ctx context.Context, prefer model.Game) model.BringToFrontResult {
	if !supported {
		return model.BringToFrontResult{Error: "Unsupported platform."}
	}
	target := g.running(ctx)
	if target == "" {
		return g.launch(prefer)
	}
	if err := g.focus(ctx, target); err != nil {
		slog.Error("focus game", "game", target, "error", err)
		return model.BringToFrontResult{Error: err.Error()}
	}
	return model.BringToFrontResult{OK: true, Game: target}
}

// launch starts a game detached from the app.
func (g *Games) launch(game model.Game) model.BringToFrontResult {
	cfg := g.config.Get()
	manual, detect, notFound := cfg.CHExePath, func() string { return g.detectCH(cfg.SongsDir) }, notFoundCH
	if game == model.GameYARG {
		manual, detect, notFound = cfg.YARGExePath, g.detectYARG, notFoundYARG
	}
	status := exeStatus(manual, detect)
	if status.Path == nil {
		slog.Warn("game not found", "game", game, "manualPath", manual)
		return model.BringToFrontResult{Error: notFound}
	}
	cmd := launchCommand(*status.Path)
	if err := cmd.Start(); err != nil {
		slog.Error("launch game", "path", *status.Path, "error", err)
		return model.BringToFrontResult{Error: err.Error()}
	}
	go reap(cmd)
	return model.BringToFrontResult{OK: true}
}

// reap collects the exit status, so that a finished game leaves no zombie.
func reap(cmd *exec.Cmd) {
	if err := cmd.Wait(); err != nil {
		slog.Info("launched game exited with an error", "path", cmd.Path, "error", err)
	}
}

// rememberedPath is where game was last seen running, if it is still there.
func (g *Games) rememberedPath(game model.Game) string {
	var path string
	if raw, ok := g.readPaths()[string(game)]; ok {
		if err := json.Unmarshal(raw, &path); err != nil {
			return ""
		}
	}
	if path == "" || !exists(path) {
		return ""
	}
	return path
}

// remember saves where a running game is, writing only on a change.
func (g *Games) remember(game model.Game, path string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.remembered[game] == path {
		return
	}
	paths := g.readPaths()
	value, err := json.Marshal(path, jsontext.AllowInvalidUTF8(true))
	if err == nil && string(paths[string(game)]) != string(value) {
		paths[string(game)] = value
		var data []byte
		data, err = json.Marshal(paths, json.Deterministic(true), jsontext.WithIndent("  "))
		if err == nil {
			err = os.MkdirAll(filepath.Dir(g.pathsFile), 0o755)
		}
		if err == nil {
			err = atomic.WriteFile(g.pathsFile, bytes.NewReader(data))
		}
	}
	if err != nil {
		slog.Warn("remember game path", "file", g.pathsFile, "game", game, "path", path, "error", err)
		return
	}
	g.remembered[game] = path
}

// readPaths returns an empty map for a missing or unreadable file.
func (g *Games) readPaths() map[string]jsontext.Value {
	paths := map[string]jsontext.Value{}
	if err := readJSON(g.pathsFile, &paths); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("ignoring remembered game paths", "error", err)
		return map[string]jsontext.Value{}
	}
	if paths == nil { // the file holds null
		return map[string]jsontext.Value{}
	}
	return paths
}

// readJSON reads a file written by this app or by a game launcher.
func readJSON(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out, jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true)); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func firstExisting(candidates ...string) string {
	for _, c := range candidates {
		if exists(c) {
			return c
		}
	}
	return ""
}
