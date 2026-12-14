// Package cli implements the publish command, its flags, prompt, output and exit codes.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
)

const (
	ExitOK          = 0
	ExitFailed      = 1
	ExitUsage       = 2
	ExitInterrupted = 130
)

type Env struct {
	Dir      string
	Environ  []string
	LookPath func(file string) (string, error)
}

type exitError struct {
	code    int
	message string
}

func (e *exitError) Error() string {
	return e.message
}

func (e *exitError) ExitCode() int {
	return e.code
}

var errInterrupted = &exitError{code: ExitInterrupted}

func Exit(err error, stderr io.Writer) int {
	if err == nil {
		return ExitOK
	}

	exit, ok := errors.AsType[*exitError](err)
	if !ok {
		_, _ = fmt.Fprintln(stderr, "publish:", err)

		return ExitUsage
	}

	if exit.message != "" {
		_, _ = fmt.Fprintln(stderr, exit.message)
	}

	return exit.code
}

func finish(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return errInterrupted
	}

	if err == nil {
		return nil
	}

	if exit, ok := errors.AsType[*exitError](err); ok {
		return exit
	}

	return &exitError{code: ExitFailed, message: "publish: " + err.Error()}
}
