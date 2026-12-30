//go:build !linux && !darwin && !windows

package games

import (
	"context"
	"os/exec"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

const (
	supported    = false
	notFoundCH   = ""
	notFoundYARG = ""
)

type osState struct{}

func (g *Games) forgetInstalls()                         {}
func (g *Games) detectCH(string) string                  { return "" }
func (g *Games) detectYARG() string                      { return "" }
func (g *Games) running(context.Context) model.Game      { return "" }
func (g *Games) focus(context.Context, model.Game) error { return nil }
func launchCommand(path string) *exec.Cmd                { return exec.Command(path) }
