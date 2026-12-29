// Package platform keeps the operating system specifics in one place: names of
// external binaries and game artifacts, and how child processes are started.
package platform

import (
	"os"
	"runtime"
	"slices"
	"strings"
)

// The operating system the app runs on.
const (
	IsWindows = runtime.GOOS == "windows"
	IsMac     = runtime.GOOS == "darwin"
	IsLinux   = runtime.GOOS == "linux"
)

// EnsureExecutable restores the execute bit that shipped binaries often lose on
// macOS and Linux. It is best effort: starting the binary reports any problem.
func EnsureExecutable(path string) {
	if IsWindows {
		return
	}
	if info, err := os.Stat(path); err == nil && info.Mode()&0o111 == 0 {
		_ = os.Chmod(path, info.Mode()|0o755)
	}
}

// OnyxBinaryName is the file name of the Onyx CLI, the Rock Band converter.
func OnyxBinaryName() string {
	if IsWindows {
		return "onyx.exe"
	}
	return "onyx"
}

// SevenZipBinaryName is the file name of the 7-Zip command line program. The
// one for macOS and Linux needs no library next to it.
func SevenZipBinaryName() string {
	if IsWindows {
		return "7z.exe"
	}
	return "7zz"
}

// CloneHeroArtifactName is what marks a Clone Hero installation next to its
// Songs folder.
func CloneHeroArtifactName() string {
	if IsMac {
		return "Clone Hero.app"
	}
	return "Clone Hero.exe"
}

// Variables the AppImage runtime points inside its own mount. A child that
// inherits them loads our bundled libraries instead of the system's and crashes.
var appImageVars = []string{
	"APPDIR", "APPIMAGE", "ARGV0", "OWD",
	"LD_LIBRARY_PATH", "LD_PRELOAD", "LD_AUDIT",
	"GTK_PATH", "GTK_EXE_PREFIX", "GTK_DATA_PREFIX",
	"GIO_MODULE_DIR", "GIO_EXTRA_MODULES",
	"GDK_PIXBUF_MODULE_FILE", "GDK_PIXBUF_MODULEDIR",
	"GST_PLUGIN_PATH", "GST_PLUGIN_SYSTEM_PATH", "GST_PLUGIN_SYSTEM_PATH_1_0",
	"GST_PLUGIN_SCANNER",
	"QT_PLUGIN_PATH", "QT_QPA_PLATFORM_PLUGIN_PATH",
	"FONTCONFIG_PATH", "FONTCONFIG_FILE",
	"XDG_DATA_DIRS", "XDG_CONFIG_DIRS",
	"PYTHONHOME", "PYTHONPATH", "PERLLIB", "PERL5LIB",
	"LOCPATH", "PIXBUF_LOADERS_CACHE",
}

// CleanChildEnv is the environment for child processes. On Linux it undoes what
// an AppImage runtime changed; elsewhere it is the current environment.
func CleanChildEnv() []string {
	environ := os.Environ()
	if !IsLinux {
		return environ
	}
	var env, restored []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(appImageVars, name) {
			env = append(env, kv)
		}
		// The runtime keeps the shell's values under this prefix. They come
		// last, so they win over what is left of the same name.
		if original, ok := strings.CutPrefix(kv, "APPIMAGE_ORIGINAL_"); ok && !strings.HasPrefix(original, "=") {
			restored = append(restored, original)
		}
	}
	return append(env, restored...)
}
