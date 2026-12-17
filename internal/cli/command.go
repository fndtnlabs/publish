package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/fndtnlabs/publish/internal/provider"
	"github.com/fndtnlabs/publish/internal/semver"
)

const long = `publish sends the staged diff to an AI CLI, proposes a Conventional Commit message
and the next version, then commits, tags v<version> and pushes after you approve.

When nothing is staged, publish stages everything. The version comes from the manifest, else
from the highest vX.Y.Z or vX.Y.Z-prerelease tag, else it is 1.0.0. The manifest is the file
that "git config publish.manifest" names from the repository root, which must exist, else
package.json in the current directory. With a manifest, the bump goes in a separate
"chore: bump to <version>" commit. Cancelling, or any failure before the commit, leaves staging
as it was.

The staged diff, up to 100,000 bytes, is sent to the provider, which runs without tools.`

var errNotAChoice = errors.New("not one of")

type choice struct {
	value   string
	allowed []string
}

func (c *choice) String() string {
	return c.value
}

func (c *choice) Set(value string) error {
	if !slices.Contains(c.allowed, value) {
		return fmt.Errorf("%w %s", errNotAChoice, strings.Join(c.allowed, ", "))
	}

	c.value = value

	return nil
}

func (*choice) Type() string {
	return "string"
}

type options struct {
	stage    bool
	yes      bool
	bump     choice
	provider choice
	model    string
}

func Command(env *Env) *cobra.Command {
	parsed := options{
		bump:     choice{allowed: levelNames()},
		provider: choice{value: "claude", allowed: provider.Names()},
	}

	command := &cobra.Command{
		Use:           "publish",
		Short:         "Commit the staged changes with an AI-written message, tag the next version and push",
		Long:          long,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(command *cobra.Command, _ []string) error {
			session := &run{
				env:     env,
				options: &parsed,
				repo:    &git{dir: env.Dir, environ: env.Environ, stderr: command.ErrOrStderr()},
				stdin:   command.InOrStdin(),
				stdout:  command.OutOrStdout(),
				stderr:  command.ErrOrStderr(),
			}

			return finish(command.Context(), session.publish(command.Context()))
		},
	}

	flags := command.Flags()
	flags.BoolVar(&parsed.stage, "stage", false, "stage all changes, as when nothing is staged")
	flags.BoolVarP(&parsed.yes, "yes", "y", false, "publish the proposal without asking")
	flags.Var(
		&parsed.bump,
		"bump",
		"version `level` to propose: major, minor, patch or prerelease "+
			"(default prerelease for a version such as 1.0.0-alpha.0, minor otherwise)",
	)
	flags.VarP(
		&parsed.provider,
		"provider",
		"p",
		"AI `CLI` that writes the message: "+strings.Join(provider.Names(), ", "),
	)
	flags.StringVarP(
		&parsed.model,
		"model",
		"m",
		"",
		"`model` the AI CLI uses (default haiku, gpt-6-luna or flash-lite)",
	)

	_ = command.RegisterFlagCompletionFunc(
		"bump",
		cobra.FixedCompletions(parsed.bump.allowed, cobra.ShellCompDirectiveNoFileComp),
	)
	_ = command.RegisterFlagCompletionFunc(
		"provider",
		cobra.FixedCompletions(parsed.provider.allowed, cobra.ShellCompDirectiveNoFileComp),
	)
	_ = command.RegisterFlagCompletionFunc("model", cobra.NoFileCompletions)

	return command
}

func levelNames() []string {
	names := make([]string, 0, len(semver.Levels()))
	for _, level := range semver.Levels() {
		names = append(names, string(level))
	}

	return names
}
