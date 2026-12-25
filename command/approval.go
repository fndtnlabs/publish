package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/fndtnlabs/cli"
	"golang.org/x/term"

	"github.com/fndtnlabs/publish/internal/cleanup"
	"github.com/fndtnlabs/publish/internal/release"
	"github.com/fndtnlabs/publish/internal/semver"
)

const (
	keyInterrupt = 0x03
	keyEscape    = 0x1b
)

type approval struct {
	call *cli.Call
	yes  bool
}

type levelKey struct {
	key   rune
	level semver.Level
}

func levelKeys() []levelKey {
	return []levelKey{
		{key: 'm', level: semver.Major},
		{key: 'n', level: semver.Minor},
		{key: 'p', level: semver.Patch},
		{key: 'r', level: semver.Prerelease},
	}
}

func (a approval) approve(ctx context.Context, proposal *release.Proposal) error {
	_, _ = fmt.Fprintf(a.call.Stderr, "\n%s\n", proposal.Stat)

	a.print(proposal)

	if a.yes {
		return nil
	}

	if !a.call.Interactive() {
		return cli.Negative("Nothing published: pass --yes to publish without a person to approve.")
	}

	for {
		a.printKeys(proposal)

		approved, err := a.answer(ctx, proposal)
		if approved || err != nil {
			return err
		}

		a.print(proposal)
	}
}

func (a approval) answer(ctx context.Context, proposal *release.Proposal) (bool, error) {
	key, err := readKey(ctx, a.call.Stdin)

	switch {
	case err != nil:
		return false, err
	case key == keyEscape:
		return false, cli.Negative("Cancelled.")
	case key == keyInterrupt:
		return false, cli.ErrInterrupted
	case key == '\r' || key == '\n':
		return true, nil
	}

	for _, choice := range levelKeys() {
		if choice.key == unicode.ToLower(rune(key)) && proposal.Offers(choice.level) {
			proposal.Level = choice.level
		}
	}

	return false, nil
}

func (a approval) print(proposal *release.Proposal) {
	version := proposal.Next().String()
	if proposal.Current != nil {
		version = proposal.Current.String() + " => " + version
	}

	_, _ = fmt.Fprintf(a.call.Stderr, "\ncommit: %s\nversion: %s\npush: %s\n",
		proposal.Message, version, proposal.Target)
}

func (a approval) printKeys(proposal *release.Proposal) {
	var keys strings.Builder

	keys.WriteString("\nenter to approve\nesc to cancel\n")

	for _, choice := range levelKeys() {
		if proposal.Offers(choice.level) {
			keys.WriteString(string(choice.key) + " to bump " + string(choice.level) + "\n")
		}
	}

	_, _ = io.WriteString(a.call.Stderr, keys.String())
}

func readKey(ctx context.Context, stdin io.Reader) (byte, error) {
	file, ok := stdin.(*os.File)
	if !ok || !term.IsTerminal(int(file.Fd())) {
		return nextByte(ctx, stdin)
	}

	state, err := term.MakeRaw(int(file.Fd()))
	if err != nil {
		return 0, fmt.Errorf("switch the terminal to raw mode: %w", err)
	}

	key, err := nextByte(ctx, file)

	restoreErr := term.Restore(int(file.Fd()), state)
	if restoreErr != nil {
		restoreErr = fmt.Errorf("restore the terminal: %w", restoreErr)
	}

	return key, cleanup.Join(err, restoreErr)
}

func nextByte(ctx context.Context, stdin io.Reader) (byte, error) {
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
		return 0, ctx.Err()
	case got := <-keys:
		if errors.Is(got.err, io.EOF) {
			return keyEscape, nil
		}

		return got.key, got.err
	}
}
