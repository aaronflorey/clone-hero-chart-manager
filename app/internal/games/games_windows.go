package games

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/shirou/gopsutil/v4/process"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

const (
	supported    = true
	notFoundCH   = "Couldn't find Clone Hero.exe. Set the correct Songs folder in Settings (Clone Hero.exe is its parent)."
	notFoundYARG = `Couldn't find YARG.exe. Set the path manually in Settings — typically at G:\YARG\Content\YARG Installs\<GUID>\installation\YARG.exe.`
)

// exeName is the image name of each game.
var exeName = map[model.Game]string{model.GameCloneHero: "Clone Hero.exe", model.GameYARG: "YARG.exe"}

type osState struct {
	// Both guarded by Games.mu.
	pathLookedUp map[model.Game]bool
	installs     map[string]installs // by name prefix
}

type installs struct {
	at        time.Time
	locations []string
}

func (g *Games) forgetInstalls() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.installs = nil
}

func (g *Games) detectCH(songsDir string) string {
	var candidates []string
	if songsDir != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(filepath.Clean(songsDir)), "Clone Hero.exe"))
	}
	candidates = append(candidates,
		`G:\Clone Hero\Clone Hero.exe`,
		`C:\Program Files\Clone Hero\Clone Hero.exe`,
		`C:\Program Files (x86)\Clone Hero\Clone Hero.exe`,
		`C:\Program Files (x86)\Steam\steamapps\common\Clone Hero\Clone Hero.exe`,
		`C:\Clone Hero\Clone Hero.exe`,
	)
	if path := firstExisting(candidates...); path != "" {
		return path
	}
	// Further sources come last, so that what the fixed places found stays.
	if path := chFromLauncher(); path != "" {
		return path
	}
	if path := g.chFromRegistry(); path != "" {
		return path
	}
	return g.rememberedPath(model.GameCloneHero)
}

func (g *Games) detectYARG() string {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		local = `C:\Users\Public\AppData\Local`
	}
	for _, root := range []string{
		`G:\YARG\Content\YARG Installs`,
		`C:\YARG\Content\YARG Installs`,
		local + `\YARG\Content\YARG Installs`,
		local + `\Programs\YARG\Content\YARG Installs`,
		`C:\Program Files\YARG\Content\YARG Installs`,
	} {
		if path := newestYARG(root); path != "" {
			return path
		}
	}
	if path := yargFromLauncher(); path != "" {
		return path
	}
	if path := g.yargFromRegistry(); path != "" {
		return path
	}
	return g.rememberedPath(model.GameYARG)
}

// newestYARG picks the newest <GUID>\installation\YARG.exe below root.
func newestYARG(root string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	var newest string
	var newestTime time.Time
	for _, e := range entries {
		exe := filepath.Join(root, e.Name(), "installation", "YARG.exe")
		info, err := os.Stat(exe)
		if err == nil && (newest == "" || info.ModTime().After(newestTime)) {
			newest, newestTime = exe, info.ModTime()
		}
	}
	return newest
}

// readLauncherFile reads a game launcher's JSON file below %APPDATA%.
func readLauncherFile(out any, parts ...string) bool {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return false
	}
	err := readJSON(filepath.Join(append([]string{appData}, parts...)...), out)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("ignoring launcher file", "error", err)
	}
	return err == nil
}

func chFromLauncher() string {
	var file struct {
		DefaultInstallID string `json:"defaultInstallId"`
		Installs         []struct {
			ID             string `json:"id"`
			ExecutablePath string `json:"executablePath"`
			Disabled       bool   `json:"disabled"`
		} `json:"installs"`
	}
	if !readLauncherFile(&file, "net.clonehero", "ch_launcher", "game_installs.json") {
		return ""
	}
	// The launcher's default install first, then the other enabled ones.
	var preferred, others []string
	for _, i := range file.Installs {
		switch {
		case i.ID == file.DefaultInstallID:
			preferred = append(preferred, i.ExecutablePath)
		case !i.Disabled:
			others = append(others, i.ExecutablePath)
		}
	}
	return firstExisting(append(preferred, others...)...)
}

func yargFromLauncher() string {
	var file struct {
		DownloadLocation string `json:"downloadLocation"`
	}
	if !readLauncherFile(&file, "in.yarg.launcher", "settings.json") || file.DownloadLocation == "" {
		return ""
	}
	return newestYARG(filepath.Join(file.DownloadLocation, "YARG Installs"))
}

func (g *Games) chFromRegistry() string {
	// Both the old game installer and the Clone Hero Launcher, whose game is in a
	// sibling "Clone Hero" folder. Clone Hero Chart
	// Manager is not the game.
	for _, loc := range g.installLocations("clone hero", "clone hero chart manager") {
		parent := filepath.Dir(loc)
		if path := firstExisting(
			filepath.Join(loc, "Clone Hero.exe"),
			filepath.Join(parent, "Clone Hero", "Clone Hero.exe"),
			filepath.Join(parent, "Clone Hero.exe"),
		); path != "" {
			return path
		}
	}
	return ""
}

func (g *Games) yargFromRegistry() string {
	for _, loc := range g.installLocations("yarc launcher", "") {
		if path := newestYARG(filepath.Join(loc, "Content", "YARG Installs")); path != "" {
			return path
		}
	}
	return ""
}

// installLocations returns the InstallLocation of the uninstall entries whose
// display name starts with prefix but not with except, ignoring case. The
// result, also an empty one, is kept for five minutes.
func (g *Games) installLocations(prefix, except string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if hit, ok := g.installs[prefix]; ok && time.Since(hit.at) < 5*time.Minute {
		return hit.locations
	}
	var locations []string
	for _, root := range []struct {
		hive registry.Key
		path string
	}{
		{registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.LOCAL_MACHINE, `Software\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.LOCAL_MACHINE, `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`},
	} {
		key, err := registry.OpenKey(root.hive, root.path, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			if !errors.Is(err, registry.ErrNotExist) {
				slog.Warn("read uninstall entries", "key", root.path, "error", err)
			}
			continue
		}
		names, err := key.ReadSubKeyNames(-1)
		if err != nil {
			slog.Warn("list uninstall entries", "key", root.path, "error", err)
		}
		for _, name := range names {
			if loc := installLocation(key, name, prefix, except); loc != "" {
				locations = append(locations, loc)
			}
		}
		key.Close()
	}
	if g.installs == nil {
		g.installs = map[string]installs{}
	}
	g.installs[prefix] = installs{at: time.Now(), locations: locations}
	return locations
}

func installLocation(parent registry.Key, name, prefix, except string) string {
	key, err := registry.OpenKey(parent, name, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	// Most entries lack one of the values or are not ours to read.
	display, _, err := key.GetStringValue("DisplayName")
	if err != nil {
		return ""
	}
	display = strings.ToLower(display)
	if !strings.HasPrefix(display, prefix) || (except != "" && strings.HasPrefix(display, except)) {
		return ""
	}
	loc, _, err := key.GetStringValue("InstallLocation")
	if err != nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(loc), `\/`)
}

// gameProcesses maps each running game to its process ids. It reads the names
// from one system snapshot, which opens no process and so also sees elevated
// games.
func gameProcesses() (map[model.Game][]uint32, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)

	found := map[model.Game][]uint32{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		name := windows.UTF16ToString(entry.ExeFile[:])
		for game, exe := range exeName {
			if strings.EqualFold(name, exe) {
				found[game] = append(found[game], entry.ProcessID)
			}
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return found, nil
}

func (g *Games) running(ctx context.Context) model.Game {
	found, err := gameProcesses()
	if err != nil {
		slog.Warn("list processes", "error", err)
		return ""
	}
	for _, game := range []model.Game{model.GameCloneHero, model.GameYARG} {
		if pids := found[game]; len(pids) > 0 {
			g.rememberRunning(ctx, game, pids[0])
			return game
		}
	}
	return ""
}

// rememberRunning looks up the path of a running game once per app run, so that
// a game started by other means can be launched later.
func (g *Games) rememberRunning(ctx context.Context, game model.Game, pid uint32) {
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
	exe, err := (&process.Process{Pid: int32(pid)}).ExeWithContext(ctx)
	if err != nil {
		slog.Warn("find running game", "game", game, "pid", pid, "error", err)
		return
	}
	if strings.EqualFold(filepath.Ext(exe), ".exe") && exists(exe) {
		g.remember(game, exe)
	}
}

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	procGetWindow       = user32.NewProc("GetWindow")
	procShowWindowAsync = user32.NewProc("ShowWindowAsync")
	procSetForeground   = user32.NewProc("SetForegroundWindow")
)

type windowSearch struct {
	pids  []uint32
	found windows.HWND
}

// Callbacks are never freed, so there is only one.
var mainWindowCallback = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(window windows.HWND, search *windowSearch) uintptr {
		const gwOwner = 4
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(window, &pid); err != nil || !slices.Contains(search.pids, pid) {
			return 1
		}
		owner, _, _ := procGetWindow.Call(uintptr(window), gwOwner)
		if owner != 0 || !windows.IsWindowVisible(window) {
			return 1
		}
		search.found = window
		return 0 // stop
	})
})

// focus restores and activates the game's main window: a visible one without an
// owner. A game without such a window is left alone.
func (g *Games) focus(_ context.Context, game model.Game) error {
	found, err := gameProcesses()
	if err != nil {
		return err
	}
	search := &windowSearch{pids: found[game]}
	// Windows holds the address while Go code runs in the callback, so it must
	// not be on the goroutine stack, which can move.
	var pinner runtime.Pinner
	pinner.Pin(search)
	defer pinner.Unpin()
	// Stopping early is reported as an error too, so only the result counts.
	err = windows.EnumWindows(mainWindowCallback(), unsafe.Pointer(search))
	if search.found == 0 {
		slog.Warn("no game window to focus", "game", game, "pids", search.pids, "error", err)
		return nil
	}
	const swRestore = 9
	procShowWindowAsync.Call(uintptr(search.found), swRestore)
	if ok, _, err := procSetForeground.Call(uintptr(search.found)); ok == 0 {
		slog.Warn("could not focus the game window", "game", game, "error", err)
	}
	return nil
}

func launchCommand(path string) *exec.Cmd {
	cmd := exec.Command(path)
	cmd.Dir = filepath.Dir(path)
	cmd.Env = platform.CleanChildEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
	return cmd
}
