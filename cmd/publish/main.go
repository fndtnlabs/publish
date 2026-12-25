// Publish commits the staged changes with a Conventional Commit message an AI CLI proposes, then
// tags the next version and pushes.
package main

import (
	"os"

	"github.com/fndtnlabs/cli"

	"github.com/fndtnlabs/publish/command"
)

func main() {
	os.Exit(cli.Main(command.New()))
}
