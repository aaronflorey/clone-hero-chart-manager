package games_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/common"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/games"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

type fakeProcess struct {
	args []string
	exe  string
}

// fakeProc makes process listing see processes, numbered from 100.
func fakeProc(t *testing.T, processes ...fakeProcess) context.Context {
	t.Helper()
	root := t.TempDir()
	for i, p := range processes {
		dir := filepath.Join(root, strconv.Itoa(100+i))
		write(t, filepath.Join(dir, "cmdline"), strings.Join(p.args, "\x00")+"\x00", 0o644)
		if p.exe != "" {
			if err := os.Symlink(p.exe, filepath.Join(dir, "exe")); err != nil {
				t.Fatal(err)
			}
		}
	}
	return context.WithValue(t.Context(), common.EnvKey, common.EnvMap{common.HostProcEnvKey: root})
}

func write(t *testing.T, path, content string, mode os.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func newGames(t *testing.T) (g *games.Games, home, dataDir string) {
	t.Helper()
	home, dataDir = t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	return games.New(config.New(dataDir, nil), dataDir), home, dataDir
}

func TestRunning(t *testing.T) {
	own, err := os.Readlink("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		processes []fakeProcess
		want      model.Game
	}{
		{"nothing", []fakeProcess{{args: []string{"/usr/bin/bash"}}, {args: nil}}, ""},
		{"wine", []fakeProcess{{args: []string{"wine", `C:\Games\Clone Hero.exe`}}}, model.GameCloneHero},
		{"flatpak", []fakeProcess{{args: []string{"flatpak", "run", "net.clonehero.CloneHero"}}}, model.GameCloneHero},
		{"clone hero preferred", []fakeProcess{{args: []string{"/g/YARG.x86_64"}}, {args: []string{"/g/CloneHero.x86_64"}}}, model.GameCloneHero},
		{"Clone Hero Chart Manager", []fakeProcess{{args: []string{"/opt/Clone Hero Chart Manager/app"}}}, ""},
		{"own process tree", []fakeProcess{{args: []string{"helper", "--dir=/home/x/YARG"}, exe: own}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, _ := newGames(t)
			var got model.Game
			if running := g.Running(fakeProc(t, tc.processes...)); running != nil {
				got = *running
			}
			if got != tc.want {
				t.Errorf("Running = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRunningGameIsRemembered(t *testing.T) {
	g, _, dataDir := newGames(t)
	file := write(t, filepath.Join(dataDir, "game-paths.json"), `{"clone-hero":"/gone","other":1}`, 0o644)
	exe := write(t, filepath.Join(t.TempDir(), "YARG.x86_64"), "", 0o755)
	wrapper := write(t, filepath.Join(t.TempDir(), "wine64"), "", 0o755)

	g.Running(fakeProc(t,
		fakeProcess{args: []string{exe}, exe: exe},
		fakeProcess{args: []string{"wine", "Clone Hero.exe"}, exe: wrapper},
	))

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"clone-hero\": \"/gone\",\n  \"other\": 1,\n  \"yarg\": \"" + exe + "\"\n}"
	if string(data) != want {
		t.Errorf("game-paths.json = %s, want %s", data, want)
	}
	if status := g.YARGExeStatus(); status.Path == nil || *status.Path != exe || !status.AutoDetected {
		t.Errorf("YARGExeStatus = %+v", status)
	}
}

func TestDetectYARGInLauncherFolders(t *testing.T) {
	g, home, _ := newGames(t)
	root := filepath.Join(home, ".local", "share", "YARC")
	write(t, filepath.Join(root, "a", "b", "c", "d", "e", "YARG"), "", 0o755) // too deep
	if got := g.Redetect(model.GameYARG); got != nil {
		t.Fatalf("found %s beyond the depth limit", *got)
	}
	want := write(t, filepath.Join(root, "Installs", "guid", "installation", "YARG.x86_64"), "", 0o755)
	if got := g.Redetect(model.GameYARG); got == nil || *got != want {
		t.Errorf("Redetect = %v, want %s", got, want)
	}
}

func TestBringToFrontLaunches(t *testing.T) {
	g, home, _ := newGames(t)
	idle := fakeProc(t)

	res := g.BringToFront(idle, model.GameYARG)
	if res.OK || !strings.HasPrefix(res.Error, "Couldn't find the YARG Linux binary.") {
		t.Fatalf("without YARG: %+v", res)
	}

	dir := filepath.Join(home, ".clonehero")
	write(t, filepath.Join(dir, "CloneHero.x86_64"), "#!/bin/sh\npwd > started.tmp && mv started.tmp started\n", 0o755)
	if res := g.BringToFront(idle, ""); !res.OK || res.Game != "" {
		t.Fatalf("launch: %+v", res)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if data, err := os.ReadFile(filepath.Join(dir, "started")); err == nil {
			if got := strings.TrimSpace(string(data)); got != dir {
				t.Errorf("game started in %s, want %s", got, dir)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the game did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func BenchmarkRunning(b *testing.B) {
	dir := b.TempDir()
	g := games.New(config.New(dir, nil), dir)
	for b.Loop() {
		g.Running(b.Context())
	}
}
