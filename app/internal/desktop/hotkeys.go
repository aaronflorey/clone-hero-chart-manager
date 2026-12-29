package desktop

import (
	"log/slog"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/auron-labs/mygo"
)

// Declared for the page, which listens for navigation actions; none is sent.
var _ = mygo.NewEvent[string]("hotkey")

// On X11 the grab of a shortcut's keys takes the focus from the window just
// before the shortcut fires. A blur this recent is that one.
const grabBlur = 200 * time.Millisecond

var printableASCII = regexp.MustCompile(`^[\x20-\x7e]+$`)

// The characters that Shift types on a US keyboard, and the keys that do.
const (
	shifted   = `!@#$%^&*()_+{}|:"<>?~`
	unshifted = `1234567890-=[]\;',./` + "`"
)

// physicalKeys rewrites an accelerator ending in a shifted character, as the
// shortcut recorder stores it, to Shift and the key. X11 alone binds shortcuts
// by character; elsewhere such an accelerator is refused.
func physicalKeys(accelerator, goos string) string {
	if goos == "linux" || accelerator == "" {
		return accelerator
	}
	modifiers, key := accelerator[:len(accelerator)-1], accelerator[len(accelerator)-1]
	i := strings.IndexByte(shifted, key)
	if i < 0 || modifiers != "" && !strings.HasSuffix(modifiers, "+") {
		return accelerator
	}
	return modifiers + "Shift+" + unshifted[i:i+1]
}

// RegisterHotkeys binds the configured global shortcut, replacing the previous
// one. A shortcut the system refuses is skipped: it is whatever the user typed.
func (d *Desktop) RegisterHotkeys() {
	// Callers run side by side; on the main thread one replaces the shortcut
	// before the next reads the setting.
	mygo.RunOnMain(d.registerHotkeys)
}

func (d *Desktop) registerHotkeys() {
	mygo.GlobalShortcut.UnregisterAll()
	accelerator := d.config.Get().Hotkeys.ToggleOverlay
	if accelerator == "" {
		return
	}
	if !printableASCII.MatchString(accelerator) {
		slog.Warn("skipped global shortcut with characters outside ASCII", "shortcut", accelerator)
		return
	}
	if err := mygo.GlobalShortcut.Register(physicalKeys(accelerator, runtime.GOOS), func() {
		hadFocus := runtime.GOOS == "linux" && time.Since(d.blurred) < grabBlur
		go d.toggle(hadFocus)
	}); err != nil {
		slog.Warn("register global shortcut", "shortcut", accelerator, "error", err)
	}
}

// UnregisterHotkeys releases the global shortcut, as while the user records a
// new one.
func (d *Desktop) UnregisterHotkeys() {
	mygo.GlobalShortcut.UnregisterAll()
}
