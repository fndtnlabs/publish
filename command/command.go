// Package command builds the publish command, for the publish executable and for programs that
// run it as one of their subcommands, such as fndtn.
package command

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/spf13/cobra"

	"github.com/fndtnlabs/publish/internal/cli"
)

// New returns the publish command, which runs in the working directory of the process with its
// environment, and reads and writes the streams cobra gives it: the process's standard streams
// unless the command or a parent sets others. New fails only when the working directory is unknown.
//
// The text of an error the command returns belongs on stderr, and is empty when the process was
// interrupted. Its ExitCode method gives the exit status; an error without one, such as one from
// cobra's own help and completion commands, exits with status 2.
func New() (*cobra.Command, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("find the working directory: %w", err)
	}

	return cli.Command(&cli.Env{Dir: dir, Environ: os.Environ(), LookPath: exec.LookPath}), nil
}
