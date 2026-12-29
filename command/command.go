// Package command declares the publish command, for the publish executable and for programs that
// run it as one of their subcommands, such as fndtn.
package command

import (
	"context"
	"fmt"
	"strings"

	"github.com/fndtnlabs/cli"
	"github.com/fndtnlabs/cli/process"

	"github.com/fndtnlabs/publish/internal/provider"
	"github.com/fndtnlabs/publish/internal/release"
	"github.com/fndtnlabs/publish/internal/semver"
)

const help = `Commit the staged changes with an AI-written message, tag the next version and push

publish sends the staged diff to an AI CLI, proposes a Conventional Commit message
and the next version, then commits, tags v<version> and pushes after you approve. It pushes to
the upstream of the current branch, which must have the name of the branch unless push.default is
upstream.

When nothing is staged, publish stages everything. The version comes from the manifest, else
from the highest vX.Y.Z or vX.Y.Z-prerelease tag, else it is 1.0.0. The manifest is the file
that "git config publish.manifest" names from the repository root, which must exist, else
package.json in the current directory, else in the nearest folder above, up to the repository
root, that has one with a version. With a manifest, the bump goes in a separate
"chore: bump to <version>" commit.

Cancelling, or any failure before the commit, leaves staging as it was. When something else
stages, commits or switches the branch before you approve, publish commits nothing and keeps what
is staged. Without --yes and without a person to approve, publish prints the proposal and publishes
nothing.

The staged diff, up to 100,000 bytes, is sent to the provider, which runs without tools or,
for Codex, in a read-only sandbox.`

type published struct {
	Commit  string `json:"commit"`
	Version string `json:"version"`
	Tag     string `json:"tag"`
}

// New returns the publish command.
func New() *cli.Command {
	stage := &cli.Flag{Name: "stage", Usage: "Stage all changes, as when nothing is staged"}
	yes := &cli.Flag{Name: "yes", Usage: "Publish the proposal without asking"}
	bump := &cli.Flag{
		Name:    "bump",
		Arg:     "level",
		Choices: semver.Levels(),
		Usage:   "Version level to propose, by default prerelease for a version such as 1.0.0-alpha.0 and minor otherwise",
	}
	writer := &cli.Flag{
		Name:    "provider",
		Arg:     "name",
		Choices: provider.Names(),
		Usage:   "AI CLI that writes the message, " + provider.Default() + " by default",
	}
	model := &cli.Flag{
		Name: "model",
		Arg:  "model",
		Usage: "Model the AI CLI uses, by default the provider's: " + strings.Join(
			provider.DefaultModels(),
			", ",
		),
	}

	return &cli.Command{
		Name:  "publish",
		Help:  help,
		Flags: []*cli.Flag{stage, yes, bump, writer, model},
		Run: func(ctx context.Context, call *cli.Call) error {
			released, err := release.Publish(ctx, &release.Options{
				Process:  process.Runner{Dir: call.Dir, Environ: call.Environ, Stderr: call.Stderr},
				Stage:    call.Bool(stage),
				Level:    semver.Level(call.String(bump)),
				Provider: call.String(writer),
				Model:    call.String(model),
				Approve:  approval{call: call, yes: call.Bool(yes)}.approve,
			})
			if err != nil {
				return err
			}

			return printReleased(call, released)
		},
	}
}

func printReleased(call *cli.Call, released *release.Release) error {
	if call.JSON() {
		return call.PrintJSON(published{
			Commit:  released.Commit,
			Version: released.Version.String(),
			Tag:     released.Tag,
		})
	}

	_, _ = fmt.Fprintln(call.Stderr)

	_, err := fmt.Fprintf(call.Stdout, "pushed %s (%s)\n", released.Tag, released.Commit)

	return err
}
