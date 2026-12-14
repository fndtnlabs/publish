// Publish commits the staged changes with a Conventional Commit message an AI CLI proposes, then
// tags the next version and pushes.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/fndtnlabs/publish/command"
	"github.com/fndtnlabs/publish/internal/cli"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	publish, err := command.New()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)

		return cli.ExitFailed
	}

	return cli.Exit(publish.ExecuteContext(ctx), os.Stderr)
}
