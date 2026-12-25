package command_test

import (
	"strings"
	"testing"

	"github.com/fndtnlabs/cli"
)

func TestKeysChangeTheBump(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name    string
		input   string
		args    []string
		shown   string
		version string
	}{
		{name: "major", input: "m\n", shown: "0.1.0 => 1.0.0", version: "1.0.0"},
		{name: "patch", input: "p\n", shown: "0.1.0 => 0.1.1", version: patched},
		{name: "ignored key", input: "x\n", shown: "0.1.0 => 0.2.0", version: "0.2.0"},
		{
			name:    "flag then key",
			input:   "p\n",
			args:    []string{"--bump=major"},
			shown:   "0.1.0 => 1.0.0",
			version: patched,
		},
		{
			name:    "yes",
			args:    []string{"--yes", bumpFlag, "patch"},
			shown:   "0.1.0 => 0.1.1",
			version: patched,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			repo := newRepository(t)

			expect(t, repo.publish(t, test.input, test.args...), cli.ExitOK, "version: "+test.shown)
			expectEqual(
				t,
				"last commit",
				repo.git(t, "log", "-1", "--format=%s"),
				"chore: bump to "+test.version,
			)
		})
	}
}

func TestYesPublishesWithoutAsking(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)

	result := repo.publish(t, "", "--yes")

	expect(t, result, cli.ExitOK, "commit: "+feature)

	if strings.Contains(result.Stderr, "enter to approve") {
		t.Errorf("--yes asked:\n%s", result.Stderr)
	}
}

func TestPrereleaseKeyReturnsToThePrereleaseBump(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	repo.setVersion(t, "0.1.0-alpha.3")

	expect(t, repo.publish(t, "mr\n"), cli.ExitOK,
		"version: 0.1.0-alpha.3 => 1.0.0\n", "r to bump prerelease\n")
	expectEqual(
		t,
		"last commit",
		repo.git(t, "log", "-1", "--format=%s"),
		"chore: bump to 0.1.0-alpha.4",
	)
}

func TestAnAgentWithoutYesSeesTheProposalAndNothingIsPublished(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	repo.environ = append(repo.environ, "CLAUDECODE=1")
	before := repo.git(t, "status", "--porcelain")

	result := repo.publish(t, approveKey)

	expect(t, result, cli.ExitNegative,
		"commit: "+feature+"\nversion: 0.1.0 => 0.2.0\n",
		"publish: Nothing published: pass --yes",
	)
	expectEqual(t, "stdout", result.Stdout, "")
	expectEqual(t, "log", repo.git(t, "log", "--format=%s"), initial)
	expectEqual(t, "status", repo.git(t, "status", "--porcelain"), before)
}
