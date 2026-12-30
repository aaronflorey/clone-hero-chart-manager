package games

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

const (
	supported    = true
	notFoundCH   = "Couldn't find CloneHero.x86_64. Install Clone Hero from clonehero.net (extract Linux.x86_64-Standalone.tar) or Flathub, and set the path in Settings if it's in a non\u2011default location."
	notFoundYARG = "Couldn't find the YARG Linux binary. Install YARG via the YARC Launcher, or set the path in Settings (typically YARG.x86_64 inside its install folder)."
)

type osState struct{}

func (g *Games) forgetInstalls() {}

func (g *Games) detectCH(songsDir string) string {
	// An unknown home leaves relative candidates that simply do not exist.
	home, _ := os.UserHomeDir()
	var candidates []string
	if songsDir != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(filepath.Clean(songsDir)), "CloneHero.x86_64"))
	}
	const flatpak = "flatpak/app/net.clonehero.CloneHero/current/active/files"
	candidates = append(candidates,
		filepath.Join(home, ".clonehero", "CloneHero.x86_64"),
		filepath.Join(home, "Clone Hero", "CloneHero.x86_64"),
		filepath.Join(home, "clonehero", "CloneHero.x86_64"),
		filepath.Join(home, "Games", "Clone Hero", "CloneHero.x86_64"),
		filepath.Join(home, ".local", "share", "Clone Hero", "CloneHero.x86_64"),
		filepath.Join(home, ".local", "share", flatpak, "CloneHero.x86_64"),
		filepath.Join(home, ".local", "share", flatpak, "bin", "CloneHero.x86_64"),
		filepath.Join("/var/lib", flatpak, "CloneHero.x86_64"),
		filepath.Join("/var/lib", flatpak, "bin", "CloneHero.x86_64"),
	)
	if path := firstExisting(candidates...); path != "" {
		return path
	}
	return g.rememberedPath(model.GameCloneHero)
}

func (g *Games) detectYARG() string {
	home, _ := os.UserHomeDir()
	isBinary := func(e fs.DirEntry) bool {
		return e.Type().IsRegular() && (e.Name() == "YARG.x86_64" || e.Name() == "YARG")
	}
	enterAll := func(fs.DirEntry) bool { return false }
	for _, root := range []string{
		"YARG", ".local/share/YARG", ".local/share/YARC", ".local/share/YARC Launcher",
		".local/share/in.yarg.launcher", "Downloads/YARG",
	} {
		// The launcher nests version folders.
		if hit := find(filepath.Join(home, root), 4, isBinary, enterAll); hit != "" {
			return hit
		}
	}
	return g.rememberedPath(model.GameYARG)
}

// running matches the whole command line, because binary names differ between
// the native build, Wine/Proton, Flatpak and wrapper scripts.
func (g *Games) running(ctx context.Context) model.Game {
	pids, err := process.PidsWithContext(ctx)
	if err != nil {
		slog.Warn("list processes", "error", err)
		return ""
	}
	slices.Sort(pids)
	// Our own process tree runs the same binary.
	own, err := os.Readlink("/proc/self/exe")
	if err != nil {
		slog.Debug("read own executable path", "error", err)
	}

	var ch, yarg bool
	for _, pid := range pids {
		if ch && yarg {
			break
		}
		// Processes come without NewProcess, which reads more about each one.
		p := &process.Process{Pid: pid}
		cmdline, err := p.CmdlineWithContext(ctx)
		if err != nil {
			continue // gone already, or not ours to read
		}
		flat := strings.Join(strings.Fields(strings.ToLower(cmdline)), "")
		// Clone Hero Chart Manager carries the game's name but is not the game.
		if strings.Contains(flat, "chartmanager") {
			continue
		}
		var game model.Game
		switch {
		case !ch && strings.Contains(flat, "clonehero"):
			game = model.GameCloneHero
		case !yarg && strings.Contains(flat, "yarg"):
			game = model.GameYARG
		default:
			continue
		}
		exe, err := p.ExeWithContext(ctx)
		if err == nil && own != "" && exe == own {
			continue
		}
		if game == model.GameCloneHero {
			ch = true
		} else {
			yarg = true
		}
		// Only the real game binary can be launched again, not Wine or a wrapper.
		if err == nil && gameBinary[game].MatchString(filepath.Base(exe)) && exists(exe) {
			g.remember(game, exe)
		}
	}

	switch {
	case ch:
		return model.GameCloneHero
	case yarg:
		return model.GameYARG
	}
	return ""
}

var gameBinary = map[model.Game]*regexp.Regexp{
	model.GameCloneHero: regexp.MustCompile(`(?i)^clonehero\.x86_64$`),
	model.GameYARG:      regexp.MustCompile(`(?i)^yarg(\.x86_64)?$`),
}

// Our own title contains "Clone Hero", so the game window is picked by id and
// ours is left out. Neither tool can activate windows of a pure Wayland
// session; games run as X clients.
const (
	focusCH = `
id=$(wmctrl -l 2>/dev/null | grep -i 'clone hero' | grep -vi 'chart manager' | head -n1 | cut -d' ' -f1)
if [ -n "$id" ]; then wmctrl -i -a "$id"; exit $?; fi
for w in $(xdotool search --name 'Clone Hero' 2>/dev/null); do
  n=$(xdotool getwindowname "$w" 2>/dev/null)
  case "$n" in
    *"Chart Manager"*) : ;;
    *) xdotool windowactivate "$w"; exit 0 ;;
  esac
done
exit 1
`
	focusYARG = `
id=$(wmctrl -l 2>/dev/null | grep -i 'yarg' | head -n1 | cut -d' ' -f1)
if [ -n "$id" ]; then wmctrl -i -a "$id"; exit $?; fi
xdotool search --name 'YARG' 2>/dev/null | head -n1 | xargs -r xdotool windowactivate
`
)

// focus is best effort: the game runs either way, so failing to switch to it is
// not an error.
func (g *Games) focus(ctx context.Context, game model.Game) error {
	script := focusCH
	if game == model.GameYARG {
		script = focusYARG
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	// No output pipes: a hung tool must not outlive the timeout through them.
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	cmd.Env = platform.CleanChildEnv()
	if err := cmd.Run(); err != nil {
		slog.Warn("could not focus the game window", "game", game, "error", err)
	}
	return nil
}

func launchCommand(path string) *exec.Cmd {
	cmd := exec.Command(path)
	cmd.Dir = filepath.Dir(path)
	cmd.Env = platform.CleanChildEnv()
	detach(cmd)
	return cmd
}
