//go:build !windows

package platform_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/platform"
)

func TestRunReportsLinesAndExitCode(t *testing.T) {
	var lines []string
	res, err := platform.Run(t.Context(), "sh", []string{"-c", `printf 'one\r\ntwo\n'; printf 'oops\npartial' >&2; read x || exit 3`},
		func(line string, stream platform.Stream) { lines = append(lines, string(stream)+":"+line) })
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(lines)
	if want := []string{"stderr:oops", "stdout:one", "stdout:two"}; !slices.Equal(lines, want) {
		t.Errorf("lines = %q, want %q", lines, want)
	}
	if res.Code != 3 || res.Stdout != "one\r\ntwo\n" || res.Stderr != "oops\npartial" {
		t.Errorf("result = %+v", res)
	}
}

func TestRunKillsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	res, err := platform.Run(ctx, "sh", []string{"-c", "echo ready; exec sleep 60"}, func(string, platform.Stream) { cancel() })
	if err != nil || res.Code == 0 {
		t.Fatalf("Run = %+v, %v; want a killed process", res, err)
	}
	if _, err := platform.Run(ctx, "sh", []string{"-c", "true"}, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("Run with a done context: %v", err)
	}
}

func TestRunMissingProgram(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if _, err := platform.Run(ctx, "/does/not/exist", nil, nil); err == nil {
		t.Error("want an error")
	}
}

func TestCleanChildEnv(t *testing.T) {
	if !platform.IsLinux {
		t.Skip("the environment is only changed on Linux")
	}
	t.Setenv("APPDIR", "/tmp/.mount_x")
	t.Setenv("LD_LIBRARY_PATH", "/tmp/.mount_x/lib")
	t.Setenv("APPIMAGE_ORIGINAL_LD_LIBRARY_PATH", "/usr/local/lib")
	res, err := platform.Run(t.Context(), "sh", []string{"-c", `printf '%s|%s' "${APPDIR-unset}" "$LD_LIBRARY_PATH"`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "unset|/usr/local/lib" {
		t.Errorf("child saw %q", res.Stdout)
	}
}
