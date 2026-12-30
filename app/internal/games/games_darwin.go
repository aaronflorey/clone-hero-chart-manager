package games

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

const (
	supported    = true
	notFoundCH   = "Couldn't find Clone Hero.app. Install it to /Applications or set the path in Settings."
	notFoundYARG = "Couldn't find YARG.app. Install YARG via the YARC Launcher, or set the path in Settings."
)

// appName is both the process name and the application name of a game.
var appName = map[model.Game]string{model.GameCloneHero: "Clone Hero", model.GameYARG: "YARG"}

type osState struct {
	pathLookedUp map[model.Game]bool // guarded by Games.mu
}

func (g *Games) forgetInstalls() {}

func (g *Games) detectCH(string) string {
	// An unknown home leaves relative candidates that simply do not exist.
	home, _ := os.UserHomeDir()
	if path := firstExisting(
		"/Applications/Clone Hero.app",
		filepath.Join(home, "Applications", "Clone Hero.app"),
		filepath.Join(home, "Clone Hero", "Clone Hero.app"),
		filepath.Join(home, "Downloads", "Clone Hero.app"),
	); path != "" {
		return path
	}
	return g.rememberedPath(model.GameCloneHero)
}

func (g *Games) detectYARG() string {
	home, _ := os.UserHomeDir()
	if path := firstExisting(
		"/Applications/YARG.app",
		filepath.Join(home, "Applications", "YARG.app"),
		filepath.Join(home, "Downloads", "YARG.app"),
	); path != "" {
		return path
	}
	// The YARC Launcher nests YARG.app in its data folder.
	isYARG := func(e fs.DirEntry) bool { return e.IsDir() && e.Name() == "YARG.app" }
	isBundle := func(e fs.DirEntry) bool { return strings.HasSuffix(e.Name(), ".app") }
	for _, dir := range []string{"YARC", "YARC Launcher", "in.yarg.launcher"} {
		root := filepath.Join(home, "Library", "Application Support", dir)
		if hit := find(root, 5, isYARG, isBundle); hit != "" {
			return hit
		}
	}
	return g.rememberedPath(model.GameYARG)
}

func (g *Games) running(ctx context.Context) model.Game {
	pids, err := process.PidsWithContext(ctx)
	if err != nil {
		slog.Warn("list processes", "error", err)
		return ""
	}
	slices.Sort(pids)
	var yarg *process.Process
	for _, pid := range pids {
		// Processes come without NewProcess, which reads more about each one.
		p := &process.Process{Pid: pid}
		name, err := p.NameWithContext(ctx)
		if err != nil {
			continue // gone already
		}
		switch name {
		case appName[model.GameCloneHero]:
			g.rememberRunning(ctx, model.GameCloneHero, p)
			return model.GameCloneHero
		case appName[model.GameYARG]:
			if yarg == nil {
				yarg = p
			}
		}
	}
	if yarg == nil {
		return ""
	}
	g.rememberRunning(ctx, model.GameYARG, yarg)
	return model.GameYARG
}

// rememberRunning looks up the bundle of a running game once per app run, so
// that a game started by other means can be launched later.
func (g *Games) rememberRunning(ctx context.Context, game model.Game, p *process.Process) {
	g.mu.Lock()
	done := g.pathLookedUp[game]
	if g.pathLookedUp == nil {
		g.pathLookedUp = map[model.Game]bool{}
	}
	g.pathLookedUp[game] = true
	g.mu.Unlock()
	if done {
		return
	}
	exe, err := p.ExeWithContext(ctx)
	if err != nil {
		slog.Warn("find running game", "game", game, "pid", p.Pid, "error", err)
		return
	}
	if i := strings.Index(exe, ".app/"); i > 0 && exists(exe[:i+4]) {
		g.remember(game, exe[:i+4])
	}
}

func (g *Games) focus(ctx context.Context, game model.Game) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	args := []string{"-e", fmt.Sprintf("tell application %q to activate", appName[game])}
	res, err := platform.Run(ctx, "osascript", args, nil)
	if err != nil {
		return err
	}
	if res.Code != 0 {
		return errors.New("Command failed: osascript " + strings.Join(args, " ") + "\n" + res.Stderr)
	}
	return nil
}

func launchCommand(path string) *exec.Cmd {
	cmd := exec.Command("open", "-a", path)
	detach(cmd)
	return cmd
}
