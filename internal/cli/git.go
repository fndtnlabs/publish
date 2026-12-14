package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

const waitDelay = 5 * time.Second

type git struct {
	dir     string
	environ []string
	stderr  io.Writer
}

func (g *git) command(ctx context.Context, args []string) *exec.Cmd {
	command := exec.CommandContext(ctx, "git", args...)
	command.Dir = g.dir
	command.Env = g.environ
	command.Stderr = g.stderr
	command.Cancel = func() error { return command.Process.Signal(os.Interrupt) }
	command.WaitDelay = waitDelay

	return command
}

func (g *git) output(ctx context.Context, args ...string) (string, error) {
	out, err := g.command(ctx, args).Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}

	return strings.TrimRight(string(out), "\n"), nil
}

func (g *git) succeeds(ctx context.Context, args ...string) (bool, error) {
	err := g.command(ctx, args).Run()

	exit, failed := errors.AsType[*exec.ExitError](err)
	if failed && exit.ExitCode() == 1 {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}

	return true, nil
}
