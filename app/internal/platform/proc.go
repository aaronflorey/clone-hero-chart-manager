package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
)

// Stream is the output a line came from.
type Stream string

// The output streams.
const (
	Stdout Stream = "stdout"
	Stderr Stream = "stderr"
)

// Result is the outcome of a finished process. Code is -1 when it was killed by
// a signal.
type Result struct {
	Code   int
	Stdout string
	Stderr string
}

// Run runs a program to completion without input, so that one asking for input
// (a password, say) sees EOF instead of hanging. A non-zero exit is reported in
// Result, not as an error. onLine, if not nil, gets each finished output line,
// one call at a time. Canceling ctx kills the process; a ctx that is already
// done starts nothing and returns its error.
func Run(ctx context.Context, exe string, args []string, onLine func(line string, stream Stream)) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	var mu sync.Mutex
	stdout := &output{mu: &mu, stream: Stdout, onLine: onLine}
	stderr := &output{mu: &mu, stream: Stderr, onLine: onLine}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.Env = CleanChildEnv()
	HideWindow(cmd)

	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && (ctx.Err() == nil || cmd.ProcessState == nil) {
		return Result{}, fmt.Errorf("run %s: %w", exe, err)
	}
	return Result{Code: cmd.ProcessState.ExitCode(), Stdout: stdout.String(), Stderr: stderr.String()}, nil
}

// output collects one stream and reports its lines.
type output struct {
	mu     *sync.Mutex
	stream Stream
	onLine func(string, Stream)
	all    bytes.Buffer
	line   int // start of the unfinished line in all
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.all.Write(p)
	for o.onLine != nil {
		rest := o.all.Bytes()[o.line:]
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break
		}
		o.line += i + 1
		o.onLine(valid(string(bytes.TrimSuffix(rest[:i], []byte("\r")))), o.stream)
	}
	return len(p), nil
}

func (o *output) String() string { return valid(o.all.String()) }

func valid(s string) string { return strings.ToValidUTF8(s, "\ufffd") }
