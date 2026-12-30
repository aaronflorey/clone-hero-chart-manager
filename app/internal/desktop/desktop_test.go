package desktop

import (
	"context"
	"encoding/json/jsontext"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/apptest"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

func TestMain(m *testing.M) { os.Exit(apptest.Run(m)) }

type fakeGames struct {
	game    *model.Game
	focused atomic.Int32
}

func (f *fakeGames) Running(context.Context) *model.Game { return f.game }

func (f *fakeGames) BringToFront(context.Context, model.Game) model.BringToFrontResult {
	f.focused.Add(1)
	return model.BringToFrontResult{OK: true}
}

// The fake display's work area is 1440x875 at y 25.
func TestPlacement(t *testing.T) {
	work := mygo.Rectangle{Y: 25, Width: 1440, Height: 875}
	large := mygo.Rectangle{X: 1440, Width: 2560, Height: 1400}
	for name, c := range map[string]struct {
		saved      *model.WindowState
		nearest    mygo.Rectangle
		scale      float64
		want       mygo.Rectangle
		positioned bool
	}{
		"first launch shrinks to the screen": {nil, work, 1, mygo.Rectangle{Width: 1440, Height: 875}, false},
		"first launch at a small scale":      {nil, work, 0.5, mygo.Rectangle{Width: 830, Height: 522}, false},
		"saved bounds": {
			&model.WindowState{X: 1500, Y: 100, Width: 1700, Height: 900}, large, 1,
			mygo.Rectangle{X: 1500, Y: 100, Width: 1700, Height: 900},
			true,
		},
		"pushed back onto its display": {
			&model.WindowState{X: 3800, Y: -100, Width: 1200, Height: 800}, large, 1,
			mygo.Rectangle{X: 2800, Y: 0, Width: 1200, Height: 800},
			true,
		},
		"grown to the minimum": {
			&model.WindowState{X: 1500, Y: 100, Width: 300, Height: 200}, large, 1,
			mygo.Rectangle{X: 1500, Y: 100, Width: 1100, Height: 700},
			true,
		},
		"on a display that is gone": {
			&model.WindowState{X: 5000, Y: 100, Width: 1200, Height: 800}, work, 1,
			mygo.Rectangle{Width: 1440, Height: 875},
			false,
		},
		"barely visible": {
			&model.WindowState{X: 1321, Y: 100, Width: 1200, Height: 800}, work, 1,
			mygo.Rectangle{Width: 1440, Height: 875},
			false,
		},
	} {
		got, positioned := placement(c.saved, work, c.nearest, c.scale)
		if got != c.want || positioned != c.positioned {
			t.Errorf("%s: %+v %v, want %+v %v", name, got, positioned, c.want, c.positioned)
		}
	}
}

func TestReminderBounds(t *testing.T) {
	work := mygo.Rectangle{X: 10, Y: 25, Width: 1000, Height: 800}
	for position, want := range map[model.ReminderPosition][2]int{
		model.ReminderTopLeft:     {40, 55},
		model.ReminderTopRight:    {720, 55},
		model.ReminderBottomLeft:  {40, 735},
		model.ReminderBottomRight: {720, 735},
		"":                        {720, 735},
	} {
		got := reminderBounds(position, work)
		if got.X != want[0] || got.Y != want[1] {
			t.Errorf("%q: %d,%d, want %v", position, got.X, got.Y, want)
		}
	}
}

func TestFormatHotkey(t *testing.T) {
	for _, c := range []struct{ accelerator, goos, want string }{
		{"Control+Shift+H", "windows", "Ctrl + Shift + H"},
		{"Super+Alt+F1", "linux", "Win + Alt + F1"},
		{"Command+Shift+I", "darwin", "⌘+⇧+I"},
		{"", "linux", "—"},
	} {
		if got := formatHotkey(c.accelerator, c.goos); got != c.want {
			t.Errorf("formatHotkey(%q, %s) = %q, want %q", c.accelerator, c.goos, got, c.want)
		}
	}
}

// The shortcut recorder stores the character typed. Only X11 binds shortcuts by
// character, so elsewhere it has to become the key that types it.
func TestShiftedCharactersBecomeTheirKeys(t *testing.T) {
	for _, c := range []struct{ accelerator, goos, want string }{
		{"Control+Shift+!", "windows", "Control+Shift+Shift+1"},
		{"Command+?", "darwin", "Command+Shift+/"},
		{"Control++", "windows", "Control+Shift+="},
		{"~", "windows", "Shift+`"},
		{"Control+Shift+!", "linux", "Control+Shift+!"},
		{"Control+I", "windows", "Control+I"},
		{"Command+F10", "darwin", "Command+F10"},
		{"Control+-", "windows", "Control+-"},
	} {
		if got := physicalKeys(c.accelerator, c.goos); got != c.want {
			t.Errorf("physicalKeys(%q, %s) = %q, want %q", c.accelerator, c.goos, got, c.want)
		}
	}
}

func start(t *testing.T, settings string, games *fakeGames) (*Desktop, *config.Store) {
	store := config.New(t.TempDir(), nil)
	if _, err := store.Set(jsontext.Value(settings)); err != nil {
		t.Fatal(err)
	}
	d := New(store, games, nil)
	d.Open()
	t.Cleanup(func() {
		d.Close()
		if window := d.Window(); window != nil {
			window.Destroy()
		}
	})
	return d, store
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

func TestWindowGeometryIsSaved(t *testing.T) {
	d, store := start(t, `{"uiScale":0.5,"windowState":{"x":20,"y":30,"width":900,"height":600,"maximized":false}}`, &fakeGames{})
	window := d.Window()
	if got := window.Bounds(); got != (mygo.Rectangle{X: 20, Y: 30, Width: 900, Height: 600}) {
		t.Fatalf("opened at %+v", got)
	}
	saved := func() model.WindowState { return *store.Get().WindowState }

	window.SetBounds(mygo.Rectangle{X: 50, Y: 60, Width: 1000, Height: 700})
	waitFor(t, "the new bounds", func() bool { return saved() == model.WindowState{X: 50, Y: 60, Width: 1000, Height: 700} })

	// The bounds a maximized window returns to are kept.
	d.ToggleMaximize()
	window.SetBounds(mygo.Rectangle{Y: 25, Width: 1440, Height: 875})
	waitFor(t, "the maximized state", func() bool { return saved().Maximized })
	if got := saved(); got != (model.WindowState{X: 50, Y: 60, Width: 1000, Height: 700, Maximized: true}) {
		t.Fatalf("saved %+v", got)
	}

	d.ToggleMaximize()
	window.SetBounds(mygo.Rectangle{X: 5, Y: 40, Width: 800, Height: 500})
	window.Close() // before the delayed save
	if got := saved(); got != (model.WindowState{X: 5, Y: 40, Width: 800, Height: 500}) {
		t.Fatalf("saved on close %+v", got)
	}
	if d.Window() != nil {
		t.Fatal("the closed window is still there")
	}
}

func TestToggleReturnsToTheGame(t *testing.T) {
	games := &fakeGames{game: new(model.GameCloneHero)}
	apptest.Reset()
	d, _ := start(t, `{"showReminder":true}`, games)
	window := d.Window()
	d.Reveal()

	d.Toggle()
	if window.IsVisible() {
		t.Fatal("the focused window did not hide")
	}
	created := apptest.Windows()
	if len(created) != 2 || games.focused.Load() != 1 {
		t.Fatalf("%d windows, game focused %d times", len(created), games.focused.Load())
	}
	reminder := created[1]
	if !reminder.IsVisible() || reminder.IsFocused() || !reminder.IgnoresMouseEvents() {
		t.Fatal("the reminder does not show out of the way")
	}

	d.Toggle()
	if !window.IsVisible() || reminder.IsVisible() {
		t.Fatal("revealing keeps the reminder, or does not show the window")
	}

	// With the window closed, the reminder must not keep the app running.
	window.Destroy()
	if got := len(mygo.Windows()); got != 0 {
		t.Fatalf("%d windows left", got)
	}
}

func TestGameChanges(t *testing.T) {
	games := &fakeGames{}
	apptest.Reset()
	d, _ := start(t, `{"showReminder":true}`, games)
	game := new(model.GameYARG)
	d.Reveal()

	d.GameChanged(game, nil)
	if len(apptest.Windows()) != 1 {
		t.Fatal("reminder over the focused window")
	}
	d.Window().Hide()
	d.GameChanged(game, nil)
	reminder := apptest.Windows()[1]
	if !reminder.IsVisible() {
		t.Fatal("no reminder as the game starts")
	}
	d.GameChanged(nil, game)
	if reminder.IsVisible() {
		t.Fatal("the reminder outlives the game")
	}
}

func TestUIScale(t *testing.T) {
	d, _ := start(t, `{"uiScale":1.25}`, &fakeGames{})
	page := d.Window().Page()
	for _, c := range []struct{ in, want float64 }{{1.25, 1.25}, {9, 3}, {0, 1}, {0.7, 0.7}} {
		d.SetUIScale(c.in)
		if got := page.ZoomFactor(); got != c.want {
			t.Errorf("scale %v zooms to %v, want %v", c.in, got, c.want)
		}
	}
}

func TestEditMenu(t *testing.T) {
	open := func(e mygo.ContextMenuEvent) (labels []string, shown bool) {
		e.Menu = mygo.NewMenu([]*mygo.MenuItem{
			{ID: mygo.ContextMenuReload, Label: "Reload"},
			{ID: mygo.ContextMenuCopy, Label: "Web Copy"},
			{ID: mygo.ContextMenuCut, Label: "Web Cut", Disabled: true},
		})
		mygo.RunOnMain(func() { editMenu(&e) })
		if e.DefaultPrevented() {
			return nil, false
		}
		for _, item := range e.Menu.Items() {
			labels = append(labels, string(item.Role)+item.Label)
		}
		return labels, true
	}
	if got, _ := open(mygo.ContextMenuEvent{Editable: true}); len(got) != 5 || got[0] != "Web Cut" || got[1] != "Web Copy" {
		t.Errorf("field menu = %q", got)
	}
	if got, _ := open(mygo.ContextMenuEvent{SelectionText: "abc"}); len(got) != 1 || got[0] != "Web Copy" {
		t.Errorf("selection menu = %q", got)
	}
	if got, shown := open(mygo.ContextMenuEvent{SelectionText: "  "}); shown {
		t.Errorf("menu over nothing = %q", got)
	}
}

func TestOpenExternalTakesWebAddressesOnly(t *testing.T) {
	apptest.Reset()
	d := New(nil, nil, nil)
	for _, u := range []string{"file:///etc/passwd", "https://example.test/a", "javascript:alert(1)", "HTTP://example.test"} {
		d.OpenExternal(u)
	}
	if got := apptest.OpenedURLs(); len(got) != 2 {
		t.Fatalf("opened %q", got)
	}
}

// X11 drops the maximized state of a window it hides.
func TestHidingKeepsTheWindowMaximized(t *testing.T) {
	d, store := start(t, `{"uiScale":0.5,"windowState":{"x":20,"y":30,"width":900,"height":600}}`, &fakeGames{})
	window := d.Window()
	want := model.WindowState{X: 20, Y: 30, Width: 900, Height: 600, Maximized: true}
	d.Reveal()
	d.ToggleMaximize()
	window.SetBounds(mygo.Rectangle{Y: 25, Width: 1440, Height: 875})

	d.Hide()
	window.Unmaximize() // what the window system does
	time.Sleep(saveDelay + 200*time.Millisecond)
	if got := *store.Get().WindowState; got != want {
		t.Fatalf("saved while hidden %+v", got)
	}
	d.Reveal()
	if !window.IsMaximized() {
		t.Fatal("revealed unmaximized")
	}
}

// Saving the settings and leaving the shortcut recorder both bind the shortcut,
// from goroutines of their own.
func TestConcurrentRegistrationBindsOnce(t *testing.T) {
	cfg := config.New(t.TempDir(), nil)
	d := New(cfg, &fakeGames{}, nil)
	defer d.UnregisterHotkeys()
	var log syncBuffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))

	for range 100 {
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(d.RegisterHotkeys)
		}
		wg.Wait()
	}
	if got := log.String(); got != "" {
		t.Fatalf("registration failed:\n%.400s", got)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
