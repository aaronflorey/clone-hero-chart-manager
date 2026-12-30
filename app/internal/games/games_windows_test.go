package games_test

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/games"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

const windowHelper = "GAMES_TEST_WINDOW"

var (
	user32         = windows.NewLazySystemDLL("user32.dll")
	createWindowEx = user32.NewProc("CreateWindowExW")
	getMessage     = user32.NewProc("GetMessageW")
	dispatch       = user32.NewProc("DispatchMessageW")
	showWindow     = user32.NewProc("ShowWindowAsync")
	isIconic       = user32.NewProc("IsIconic")
)

func TestMain(m *testing.M) {
	if os.Getenv(windowHelper) != "" {
		showGameWindow()
		return
	}
	os.Exit(m.Run())
}

// showGameWindow prints the handle of a new window and serves it until killed.
func showGameWindow() {
	runtime.LockOSThread()
	const overlappedVisible = 0x00CF0000 | 0x10000000
	class, _ := windows.UTF16PtrFromString("STATIC")
	title, _ := windows.UTF16PtrFromString("Clone Hero")
	window, _, err := createWindowEx.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		overlappedVisible, 100, 100, 300, 200, 0, 0, 0, 0)
	if window == 0 {
		panic(err)
	}
	os.Stdout.WriteString(strconv.FormatUint(uint64(window), 10) + "\n")
	var msg [16]uintptr // larger than MSG
	for {
		if ok, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0); int32(ok) <= 0 {
			return
		}
		dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// startFakeGame runs a copy of the test binary as Clone Hero.exe.
func startFakeGame(t *testing.T) (exe string, window uintptr) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	exe = filepath.Join(t.TempDir(), "Clone Hero.exe")
	dst, err := os.Create(exe)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(dst, src)
	if closeErr := dst.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), windowHelper+"=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	handle, err := strconv.ParseUint(strings.TrimSpace(line), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return exe, uintptr(handle)
}

func waitIconic(t *testing.T, window uintptr, want bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, _, _ := isIconic.Call(window)
		if (got != 0) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("window minimized = %v, want %v", !want, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

//go:noinline
func atDepth(depth int, f func()) byte {
	var frame [128]byte
	if depth == 0 {
		f()
	} else {
		frame[depth%len(frame)] = atDepth(depth-1, f)
	}
	return frame[0]
}

func TestRunningGameIsFoundAndRestored(t *testing.T) {
	dir := t.TempDir()
	g := games.New(config.New(dir, nil), dir)
	exe, window := startFakeGame(t)

	if got := g.Running(t.Context()); got == nil || *got != model.GameCloneHero {
		t.Fatalf("Running = %v", got)
	}
	if saved, err := os.ReadFile(filepath.Join(dir, "game-paths.json")); err != nil ||
		!strings.Contains(string(saved), filepath.Base(filepath.Dir(exe))) {
		t.Errorf("game-paths.json = %s, %v", saved, err)
	}

	// The window search must survive the goroutine stack moving while Windows
	// enumerates, so start it from many stack depths.
	for depth := range 64 {
		const swMinimize = 6
		showWindow.Call(window, swMinimize)
		waitIconic(t, window, true)
		done := make(chan model.BringToFrontResult)
		go func() {
			var result model.BringToFrontResult
			atDepth(depth, func() { result = g.BringToFront(t.Context(), "") })
			done <- result
		}()
		if result := <-done; !result.OK || result.Game != model.GameCloneHero {
			t.Fatalf("BringToFront at depth %d = %+v", depth, result)
		}
		waitIconic(t, window, false)
	}
}
