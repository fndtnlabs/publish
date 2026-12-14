package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/fndtnlabs/publish/internal/semver"
)

const (
	keyInterrupt = 0x03
	keyEscape    = 0x1b
)

var errCancelled = &exitError{code: ExitFailed, message: "publish: cancelled"}

type action int

const (
	keepAsking action = iota
	approveProposal
	cancelProposal
	interruptProposal
)

type proposal struct {
	message string
	current *semver.Version
	level   semver.Level
}

func (p *proposal) next() semver.Version {
	if p.current == nil {
		return semver.Version{Major: 1}
	}

	return p.current.Bump(p.level)
}

func (p *proposal) print(out io.Writer) {
	version := p.next().String()
	if p.current != nil {
		version = p.current.String() + " => " + version
	}

	_, _ = fmt.Fprintf(out, "\ncommit: %s\nversion: %s\n", p.message, version)
}

func (p *proposal) printKeys(out io.Writer) {
	var keys strings.Builder

	keys.WriteString("\nenter to approve\nesc to cancel\n")

	if p.current != nil {
		for _, choice := range []struct {
			key   string
			level semver.Level
		}{
			{key: "m", level: semver.Major},
			{key: "n", level: semver.Minor},
			{key: "p", level: semver.Patch},
			{key: "r", level: semver.Prerelease},
		} {
			if p.offers(choice.level) {
				keys.WriteString(choice.key + " to bump " + string(choice.level) + "\n")
			}
		}
	}

	_, _ = io.WriteString(out, keys.String())
}

func (p *proposal) offers(level semver.Level) bool {
	if level == p.level || p.current == nil {
		return false
	}

	return level != semver.Prerelease || p.current.Prerelease != ""
}

func (p *proposal) approve(
	ctx context.Context,
	stdin io.Reader,
	stdout io.Writer,
	yes bool,
) (semver.Version, error) {
	p.print(stdout)

	for !yes {
		p.printKeys(stdout)

		key, err := readKey(ctx, stdin)
		if errors.Is(err, io.EOF) {
			return semver.Version{}, errCancelled
		}

		if err != nil {
			return semver.Version{}, fmt.Errorf("read a key: %w", err)
		}

		switch p.press(key) {
		case approveProposal:
			return p.next(), nil
		case cancelProposal:
			return semver.Version{}, errCancelled
		case interruptProposal:
			return semver.Version{}, errInterrupted
		case keepAsking:
		}

		p.print(stdout)
	}

	return p.next(), nil
}

func (p *proposal) press(key byte) action {
	switch key {
	case '\r', '\n':
		return approveProposal
	case keyEscape:
		return cancelProposal
	case keyInterrupt:
		return interruptProposal
	}

	if level := levelForKey(key); level != "" && p.offers(level) {
		p.level = level
	}

	return keepAsking
}

func levelForKey(key byte) semver.Level {
	switch key {
	case 'm', 'M':
		return semver.Major
	case 'n', 'N':
		return semver.Minor
	case 'p', 'P':
		return semver.Patch
	case 'r', 'R':
		return semver.Prerelease
	default:
		return ""
	}
}

func readKey(ctx context.Context, stdin io.Reader) (byte, error) {
	if file, ok := stdin.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		state, err := term.MakeRaw(int(file.Fd()))
		if err != nil {
			return 0, fmt.Errorf("switch the terminal to raw mode: %w", err)
		}

		defer func() { _ = term.Restore(int(file.Fd()), state) }()
	}

	type read struct {
		key byte
		err error
	}

	keys := make(chan read, 1)

	go func() {
		var key [1]byte

		_, err := io.ReadFull(stdin, key[:])
		keys <- read{key: key[0], err: err}
	}()

	select {
	case <-ctx.Done():
		return 0, fmt.Errorf("wait for a key: %w", ctx.Err())
	case got := <-keys:
		return got.key, got.err
	}
}
