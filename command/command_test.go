package command_test

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fndtnlabs/cli"
	"github.com/fndtnlabs/cli/clitest"

	"github.com/fndtnlabs/publish/command"
)

const stub = `#!/bin/sh
printf '%s\n' "$@" > "$STUB_DIR/args"
cat > "$STUB_DIR/stdin"
[ -e "$STUB_DIR/fail" ] && exit 1
cat "$STUB_DIR/output"
`

const (
	manifest = `{
  "name": "demo",
  "version": "0.1.0",
  "private": true
}
`
	feature        = "feat(auth.ts): add authentication with JWT"
	initial        = "initial"
	approveKey     = "\n"
	escapeKey      = "\x1b"
	interruptKey   = "\x03"
	prompted       = "enter to approve"
	manifestName   = "package.json"
	nestedManifest = "npm/cli/package.json"
	patched        = "0.1.1"
	bumpFlag       = "--bump"
	providerFlag   = "--provider"
	behindRemote   = "publish: origin/main has commits that this branch lacks, " +
		"so nothing was committed: bring them in, as \"git pull\" does, and run publish again\n"
	changed = "publish: the branch or the staging area changed while publish ran, " +
		"so nothing was committed: run publish again\n"
)

type repository struct {
	dir     string
	remote  string
	bin     string
	environ []string
}

func newRepository(t *testing.T) *repository {
	t.Helper()

	root := t.TempDir()
	repo := &repository{
		dir:    filepath.Join(root, "repo"),
		remote: filepath.Join(root, "remote.git"),
		bin:    filepath.Join(root, "bin"),
	}
	repo.environ = []string{
		"PATH=" + repo.bin + ":/usr/bin:/bin",
		"HOME=" + root,
		"STUB_DIR=" + repo.bin,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	}

	write(t, filepath.Join(repo.bin, "claude"), stub)

	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	write(t, filepath.Join(repo.bin, "git"), "#!/bin/sh\nexec '"+git+"' \"$@\"\n")

	repo.respond(t, `{"type":"feat","scope":"auth.ts","message":"add authentication with JWT"}`)
	repo.gitIn(t, root, "init", "-q", "--bare", "-b", "main", repo.remote)
	repo.gitIn(t, root, "init", "-q", "-b", "main", repo.dir)
	write(t, repo.path(manifestName), manifest)
	repo.git(t, "add", manifestName)
	repo.git(t, "commit", "-q", "-m", initial)
	repo.git(t, "remote", "add", "origin", repo.remote)
	repo.git(t, "push", "-q", "-u", "origin", "main")
	write(t, repo.path("auth.ts"), "export const sign = () => \"jwt\"\n")

	return repo
}

func (r *repository) path(name string) string {
	return filepath.Join(r.dir, name)
}

func write(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(content)
}

func (r *repository) respond(t *testing.T, commit string) {
	t.Helper()

	write(t, filepath.Join(r.bin, "output"), `{"is_error":false,"structured_output":`+commit+`}`)
}

func (r *repository) providerCalled() bool {
	_, err := os.Stat(filepath.Join(r.bin, "stdin"))

	return err == nil
}

func (r *repository) git(t *testing.T, args ...string) string {
	t.Helper()

	return r.gitIn(t, r.dir, args...)
}

func (r *repository) gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()

	process := exec.CommandContext(t.Context(), "git", args...)
	process.Dir = dir
	process.Env = r.environ

	out, err := process.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}

	return strings.TrimRight(string(out), "\n")
}

func (r *repository) remoteGit(t *testing.T, args ...string) string {
	t.Helper()

	return r.git(t, append([]string{"--git-dir", r.remote}, args...)...)
}

func (r *repository) commitOnRemote(t *testing.T) {
	t.Helper()

	commit := r.remoteGit(t, "commit-tree", "main^{tree}", "-p", "main", "-m", "other")
	r.remoteGit(t, "update-ref", "refs/heads/main", commit)
}

func (r *repository) setVersion(t *testing.T, version string) {
	t.Helper()

	write(t, r.path(manifestName), strings.Replace(manifest, "0.1.0", version, 1))
	r.git(t, "commit", "-q", "-am", "set "+version)
}

func (r *repository) env(stdin io.Reader) *cli.Env {
	return &cli.Env{
		Dir:            r.dir,
		Environ:        r.environ,
		Stdin:          stdin,
		StdinTerminal:  true,
		StderrTerminal: true,
	}
}

func (r *repository) publish(t *testing.T, input string, args ...string) clitest.Result {
	t.Helper()

	return clitest.Run(t, command.New(), r.env(strings.NewReader(input)), args...)
}

func expect(t *testing.T, result clitest.Result, code int, texts ...string) {
	t.Helper()

	if result.Code != code {
		t.Errorf(
			"exit code %d, want %d\nstdout:\n%s\nstderr:\n%s",
			result.Code,
			code,
			result.Stdout,
			result.Stderr,
		)
	}

	for _, text := range texts {
		if !strings.Contains(result.Stdout+result.Stderr, text) {
			t.Errorf(
				"output lacks %q\nstdout:\n%s\nstderr:\n%s",
				text,
				result.Stdout,
				result.Stderr,
			)
		}
	}
}

func expectEqual(t *testing.T, what, got, want string) {
	t.Helper()

	if got != want {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func TestApprovingCommitsBumpsTagsAndPushes(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)

	result := repo.publish(t, approveKey)

	expect(t, result, cli.ExitOK,
		"auth.ts | 1 +",
		"commit: "+feature+"\nversion: 0.1.0 => 0.2.0\npush: origin/main\n",
		"enter to approve\nesc to cancel\nm to bump major\np to bump patch\n\n",
	)
	expectEqual(t, "stdout", result.Stdout, "pushed v0.2.0 ("+feature+")\n")
	expectEqual(t, "remote log", repo.remoteGit(t, "log", "--format=%s", "main"),
		"chore: bump to 0.2.0\n"+feature+"\n"+initial)
	expectEqual(
		t,
		"change commit",
		repo.git(t, "show", "--format=", "--name-only", "HEAD~1"),
		"auth.ts",
	)
	expectEqual(
		t,
		"bump commit",
		repo.git(t, "show", "--format=", "--name-only", "HEAD"),
		manifestName,
	)
	expectEqual(
		t,
		"tagged commit",
		repo.remoteGit(t, "rev-list", "-n1", "v0.2.0"),
		repo.git(t, "rev-parse", "HEAD"),
	)
	expectEqual(t, "tag type", repo.remoteGit(t, "cat-file", "-t", "v0.2.0"), "tag")
	expectEqual(t, manifestName, read(t, repo.path(manifestName)),
		strings.Replace(manifest, "0.1.0", "0.2.0", 1))

	if !strings.Contains(read(t, filepath.Join(repo.bin, "stdin")), "export const sign") {
		t.Error("the provider did not receive the diff")
	}
}

func TestOnlyStagedChangesAreCommitted(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	write(t, repo.path("notes.md"), "notes\n")
	repo.git(t, "add", "auth.ts")

	expect(t, repo.publish(t, approveKey), cli.ExitOK)
	expectEqual(
		t,
		"change commit",
		repo.git(t, "show", "--format=", "--name-only", "HEAD~1"),
		"auth.ts",
	)
	expectEqual(t, "status", repo.git(t, "status", "--porcelain"), "?? notes.md")
}

func TestStageCommitsEverything(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	write(t, repo.path("notes.md"), "notes\n")
	repo.git(t, "add", "auth.ts")

	expect(t, repo.publish(t, approveKey, "--stage"), cli.ExitOK)
	expectEqual(
		t,
		"change commit",
		repo.git(t, "show", "--format=", "--name-only", "HEAD~1"),
		"auth.ts\nnotes.md",
	)
	expectEqual(t, "status", repo.git(t, "status", "--porcelain"), "")
}

func TestFailuresBeforeTheCommitRestoreStaging(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name  string
		input string
		setup func(t *testing.T, repo *repository)
		error string
		code  int
	}{
		{name: "escape", input: escapeKey, error: "publish: Cancelled.", code: cli.ExitNegative},
		{name: "closed input", input: "", error: "publish: Cancelled.", code: cli.ExitNegative},
		{
			name:  "provider failure",
			input: approveKey,
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				write(t, filepath.Join(repo.bin, "fail"), "")
			},
			error: "publish: claude: exit status 1\n",
		},
		{
			name:  "rejected commit",
			input: approveKey,
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				write(t, repo.path(".git/hooks/pre-commit"), "#!/bin/sh\nexit 1\n")
			},
			error: "publish: git commit -q -m " + feature + ": exit status 1\n",
		},
		{
			name:  "tag exists",
			input: approveKey,
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "tag", "v0.2.0")
			},
			error: "publish: tag v0.2.0 already exists\n",
		},
		{
			name:  "tag exists on the remote",
			input: approveKey,
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "tag", "-a", "v0.2.0", "-m", "other")
				repo.git(t, "push", "-q", "origin", "v0.2.0")
				repo.git(t, "tag", "-d", "v0.2.0")
			},
			error: "publish: tag v0.2.0 already exists on origin\n",
		},
		{
			name:  "new commits on the remote",
			input: approveKey,
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.commitOnRemote(t)
			},
			error: behindRemote,
		},
		{
			name:  "fetched commits of the remote",
			input: approveKey,
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.commitOnRemote(t)
				repo.git(t, "fetch", "-q")
			},
			error: behindRemote,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			repo := newRepository(t)
			write(t, repo.path("notes.md"), "one\n")
			repo.git(t, "add", "notes.md")
			write(t, repo.path("notes.md"), "one\ntwo\n")

			if test.setup != nil {
				test.setup(t, repo)
			}

			before := repo.git(t, "status", "--porcelain")

			expect(t, repo.publish(t, test.input, "--stage"),
				cmp.Or(test.code, cli.ExitFailed), test.error)
			expectEqual(t, "log", repo.git(t, "log", "--format=%s"), initial)
			expectEqual(t, "status", repo.git(t, "status", "--porcelain"), before)
			expectEqual(t, "staged notes.md", repo.git(t, "show", ":notes.md"), "one")
			expectEqual(t, manifestName, read(t, repo.path(manifestName)), manifest)
		})
	}
}

func TestCancellingKeepsTheMarksOfTheIndex(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	write(t, repo.path("config.yml"), "token: none\n")
	write(t, repo.path("cache.json"), "{}\n")
	repo.git(t, "add", "config.yml", "cache.json")
	repo.git(t, "commit", "-q", "-m", "config")
	repo.git(t, "update-index", "--skip-worktree", "config.yml")
	repo.git(t, "update-index", "--assume-unchanged", "cache.json")
	write(t, repo.path("config.yml"), "token: mine\n")

	expect(t, repo.publish(t, escapeKey), cli.ExitNegative)
	expectEqual(t, "marks", repo.git(t, "ls-files", "-v"),
		"h cache.json\nS config.yml\nH "+manifestName)
	expectEqual(t, "status", repo.git(t, "status", "--porcelain"), "?? auth.ts")
}

func TestAnEditOfTheManifestDuringTheRunIsKept(t *testing.T) {
	t.Parallel()

	const edit = "sed -i.bak s/true/false/ package.json && rm package.json.bak\n"

	edited := strings.Replace(manifest, "true", "false", 1)

	for _, test := range []struct {
		name     string
		writer   string
		hook     string
		code     int
		text     string
		log      string
		manifest string
	}{
		{
			name:     "unstaged at the prompt",
			writer:   stub + edit,
			code:     cli.ExitFailed,
			text:     "\npublish: package.json has unstaged changes\n",
			log:      initial,
			manifest: edited,
		},
		{
			name:     "staged at the prompt",
			writer:   stub + edit + "git add package.json\n",
			code:     cli.ExitFailed,
			text:     "\n" + changed,
			log:      initial,
			manifest: edited,
		},
		{
			name:   "unstaged during the commit",
			writer: stub,
			hook:   "#!/bin/sh\n" + edit,
			code:   cli.ExitFailed,
			text: "\npublish: release v0.2.0 stopped after the change commit, " +
				"before the push was confirmed: package.json has unstaged changes\n",
			log:      feature + "\n" + initial,
			manifest: edited,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			repo := newRepository(t)
			write(t, filepath.Join(repo.bin, "claude"), test.writer)

			if test.hook != "" {
				write(t, repo.path(".git/hooks/post-commit"), test.hook)
			}

			expect(t, repo.publish(t, approveKey), test.code, test.text)
			expectEqual(t, "log", repo.git(t, "log", "--format=%s"), test.log)
			expectEqual(t, manifestName, read(t, repo.path(manifestName)), test.manifest)
		})
	}
}

func TestWhatOthersStageDuringTheRunIsNeitherCommittedNorLost(t *testing.T) {
	t.Parallel()

	const staysStaged = "restore the staging area: it changed while publish ran, " +
		"so it stays as it is, with what publish staged: \"git read-tree -i -m "

	for _, test := range []struct {
		name  string
		add   string
		input string
		code  int
		texts []string
	}{
		{
			name:  "approved",
			add:   "auth.ts",
			input: approveKey,
			code:  cli.ExitFailed,
			texts: []string{changed},
		},
		{
			name:  "cancelled",
			add:   "auth.ts",
			input: escapeKey,
			code:  cli.ExitNegative,
			texts: []string{"publish: Cancelled.\n"},
		},
		{
			name:  "approved after publish staged",
			input: approveKey,
			code:  cli.ExitFailed,
			texts: []string{changed, staysStaged},
		},
		{
			name:  "cancelled after publish staged",
			input: escapeKey,
			code:  cli.ExitFailed,
			texts: []string{"publish: Cancelled.\n", staysStaged},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			repo := newRepository(t)
			write(t, filepath.Join(repo.bin, "claude"),
				stub+"echo x > other.ts\ngit add other.ts\n")

			if test.add != "" {
				repo.git(t, "add", test.add)
			}

			result := repo.publish(t, test.input)

			expect(t, result, test.code, test.texts...)
			expectEqual(t, "log", repo.git(t, "log", "--format=%s"), initial)
			expectEqual(t, "staged files",
				repo.git(t, "diff", "--cached", "--name-only"), "auth.ts\nother.ts")

			if test.add != "" && strings.Contains(result.Stderr, "restore") {
				t.Errorf("restored a staging area that publish did not change:\n%s", result.Stderr)
			}
		})
	}
}

func TestABranchThatChangesDuringTheRunIsNotCommittedTo(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ name, change, log string }{
		{name: "switched", change: "git switch -q next\n", log: initial},
		{
			name:   "committed to",
			change: "git commit -q --allow-empty -m other\n",
			log:    "other\n" + initial,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			repo := newRepository(t)
			repo.git(t, "push", "-q", "origin", "main:next")
			repo.git(t, "branch", "-q", "next", "origin/next")
			repo.git(t, "add", "auth.ts")
			write(t, filepath.Join(repo.bin, "claude"), stub+test.change)

			expect(t, repo.publish(t, approveKey), cli.ExitFailed, "\n"+changed)
			expectEqual(t, "log", repo.git(t, "log", "--format=%s"), test.log)
			expectEqual(t, "remote log", repo.remoteGit(t, "log", "--format=%s", "main"), initial)
		})
	}
}

func TestAnotherBranchIsPublishedToOnlyWithPushDefaultUpstream(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	repo.git(t, "switch", "-q", "-c", "topic", "origin/main")

	expect(t, repo.publish(t, approveKey), cli.ExitFailed,
		"publish: branch topic would push to origin/main, not to a branch of its own: "+
			"run \"git push -u origin topic\" first, "+
			"or \"git config push.default upstream\" to publish to origin/main\n")

	if repo.providerCalled() {
		t.Error("the provider was asked")
	}

	repo.git(t, "config", "push.default", "upstream")

	expect(t, repo.publish(t, approveKey), cli.ExitOK, "\npush: origin/main\n", "pushed v0.2.0")
	expectEqual(t, "remote log", repo.remoteGit(t, "log", "--format=%s", "main"),
		"chore: bump to 0.2.0\n"+feature+"\n"+initial)
}

func TestTheVersionOfThePackageIsBumpedNotThatOfAnotherKey(t *testing.T) {
	t.Parallel()

	const nested = `{"config":{"version":"0.1.0"},"version":"0.1.0"}` + "\n"

	repo := newRepository(t)
	write(t, repo.path(manifestName), nested)
	repo.git(t, "commit", "-q", "-am", "configure")

	expect(t, repo.publish(t, approveKey), cli.ExitOK, "pushed v0.2.0")
	expectEqual(t, manifestName, read(t, repo.path(manifestName)),
		`{"config":{"version":"0.1.0"},"version":"0.2.0"}`+"\n")
}

func TestRefusesBeforeAskingTheProvider(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name  string
		args  []string
		setup func(t *testing.T, repo *repository)
		code  int
		error string
	}{
		{
			name:  "unknown flag",
			args:  []string{"--bogus"},
			code:  cli.ExitFailed,
			error: "Unknown flag --bogus for publish.",
		},
		{
			name:  "argument",
			args:  []string{"now"},
			code:  cli.ExitFailed,
			error: `publish takes no operands, but got "now".`,
		},
		{
			name:  "unsupported bump",
			args:  []string{bumpFlag, "huge"},
			code:  cli.ExitFailed,
			error: `--bump takes major, minor, patch or prerelease, not "huge".`,
		},
		{
			name:  "unsupported provider",
			args:  []string{providerFlag, "unknown"},
			code:  cli.ExitFailed,
			error: `--provider takes claude, codex or gemini, not "unknown".`,
		},
		{
			name:  "missing value",
			args:  []string{providerFlag},
			code:  cli.ExitFailed,
			error: "--provider needs a name.",
		},
		{
			name:  "empty value",
			args:  []string{"--bump="},
			code:  cli.ExitFailed,
			error: `--bump takes major, minor, patch or prerelease, not "".`,
		},
		{
			name:  "missing executable",
			args:  []string{providerFlag, "codex"},
			code:  cli.ExitFailed,
			error: "publish: codex: executable file not found in $PATH",
		},
		{
			name:  "release without prerelease",
			args:  []string{bumpFlag, "prerelease"},
			code:  cli.ExitFailed,
			error: "publish: a prerelease bump needs a prerelease version",
		},
		{
			name: "detached",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "checkout", "-q", "--detach")
			},
			code:  cli.ExitFailed,
			error: "publish: HEAD is detached\n",
		},
		{
			name: "no upstream",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "branch", "-q", "--unset-upstream")
			},
			code:  cli.ExitFailed,
			error: "publish: branch main has no upstream\n",
		},
		{
			name: "upstream in this repository",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "switch", "-q", "-c", "topic", "--track", "main")
			},
			code: cli.ExitFailed,
			error: "publish: branch topic tracks a branch of this repository, " +
				"not one of a remote: run \"git push -u <remote> topic\" first\n",
		},
		{
			name: "nothing to commit",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "add", "auth.ts")
				repo.git(t, "commit", "-q", "-m", "auth")
			},
			code:  cli.ExitFailed,
			error: "publish: nothing to commit\n",
		},
		{
			name: "unstaged package.json",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "add", "auth.ts")
				write(t, repo.path(manifestName), strings.Replace(manifest, "true", "false", 1))
			},
			code:  cli.ExitFailed,
			error: "publish: package.json has unstaged changes",
		},
		{
			name: "untracked package.json",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "rm", "-q", "--cached", manifestName)
				repo.git(t, "commit", "-q", "-m", "stop tracking package.json")
				repo.git(t, "add", "auth.ts")
			},
			code:  cli.ExitFailed,
			error: "publish: package.json is not tracked by git\n",
		},
		{
			name: "configured manifest missing",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "config", "publish.manifest", nestedManifest)
			},
			code:  cli.ExitFailed,
			error: "publish: publish.manifest names " + nestedManifest + ", which does not exist",
		},
		{
			name: "configured manifest empty",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "config", "publish.manifest", "")
			},
			code:  cli.ExitFailed,
			error: "publish: publish.manifest is empty",
		},
		{
			name: "unstaged configured manifest",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.nestManifest(t)
				repo.git(t, "add", "auth.ts")
				write(t, repo.path(nestedManifest), strings.Replace(manifest, "true", "false", 1))
			},
			code:  cli.ExitFailed,
			error: "publish: " + nestedManifest + " has unstaged changes",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			repo := newRepository(t)

			if test.setup != nil {
				test.setup(t, repo)
			}

			before := repo.git(t, "status", "--porcelain")

			expect(t, repo.publish(t, approveKey, test.args...), test.code, test.error)
			expectEqual(t, "status", repo.git(t, "status", "--porcelain"), before)

			if repo.providerCalled() {
				t.Error("the provider was asked")
			}
		})
	}
}

func TestRejectsAnInvalidManifestVersion(t *testing.T) {
	t.Parallel()

	for _, version := range []string{
		"1.08.0", "01.0.0", "1.0.0-", "1.0.0-beta..1", "1.0.0-alpha.007",
	} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()

			repo := newRepository(t)
			repo.setVersion(t, version)

			expect(
				t,
				repo.publish(t, approveKey),
				cli.ExitFailed,
				"publish: package.json: version '"+version+"' is not X.Y.Z or X.Y.Z-prerelease",
			)
		})
	}
}

func TestPrereleaseBumpsByDefault(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	repo.setVersion(t, "0.1.0-alpha.0")

	result := repo.publish(t, approveKey)

	expect(t, result, cli.ExitOK,
		"version: 0.1.0-alpha.0 => 0.1.0-alpha.1",
		"m to bump major\nn to bump minor\np to bump patch\n",
	)

	if strings.Contains(result.Stderr, "r to bump prerelease") {
		t.Errorf("offered the level already chosen:\n%s", result.Stderr)
	}

	expectEqual(
		t,
		"tagged commit",
		repo.remoteGit(t, "rev-list", "-n1", "v0.1.0-alpha.1"),
		repo.git(t, "rev-parse", "HEAD"),
	)
}

func TestWithoutManifestTheHighestTagIsBumped(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	repo.git(t, "rm", "-q", manifestName)
	repo.git(t, "commit", "-q", "-m", "drop package.json")

	for _, tag := range []string{"v1.2.0", "v1.10.0-rc.1", "v1.10.0", "v0.9.0-alpha.1"} {
		repo.git(t, "tag", tag)
	}

	repo.git(t, "push", "-q", "origin", "main")

	expect(t, repo.publish(t, approveKey), cli.ExitOK, "version: 1.10.0 => 1.11.0")
	expectEqual(t, "remote log", repo.remoteGit(t, "log", "--format=%s", "main"),
		feature+"\ndrop package.json\n"+initial)
	expectEqual(
		t,
		"tagged commit",
		repo.remoteGit(t, "rev-list", "-n1", "v1.11.0"),
		repo.git(t, "rev-parse", "HEAD"),
	)
}

func TestWithoutManifestAPrereleaseTagStaysAPrerelease(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	repo.git(t, "rm", "-q", manifestName)
	repo.git(t, "commit", "-q", "-m", "drop package.json")

	for _, tag := range []string{"v0.1.0", "v0.2.0-alpha.1"} {
		repo.git(t, "tag", tag)
	}

	repo.git(t, "push", "-q", "origin", "main")

	expect(t, repo.publish(t, approveKey), cli.ExitOK, "version: 0.2.0-alpha.1 => 0.2.0-alpha.2")
	expectEqual(
		t,
		"tagged commit",
		repo.remoteGit(t, "rev-list", "-n1", "v0.2.0-alpha.2"),
		repo.git(t, "rev-parse", "HEAD"),
	)
}

func TestAManifestWithoutAVersionLeavesTheTagsToTheFoldersBelow(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	write(t, repo.path(manifestName), `{"private":true}`+"\n")
	repo.git(t, "commit", "-q", "-am", "drop the version")
	repo.git(t, "tag", "v1.2.0")
	repo.dir = repo.path("src")
	write(t, repo.path("index.ts"), "export {}\n")

	expect(t, repo.publish(t, approveKey), cli.ExitOK, "version: 1.2.0 => 1.3.0")
}

func (r *repository) nestManifest(t *testing.T) {
	t.Helper()

	write(t, r.path(nestedManifest), manifest)
	r.git(t, "rm", "-q", manifestName)
	r.git(t, "add", nestedManifest)
	r.git(t, "commit", "-q", "-m", "move package.json")
	r.git(t, "push", "-q", "origin", "main")
	r.git(t, "config", "publish.manifest", nestedManifest)
}

func TestTheNearestManifestAboveWithAVersionIsBumped(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	write(t, repo.path(nestedManifest), manifest)
	write(t, repo.path("npm/cli/src/package.json"), `{"type":"module"}`)
	repo.git(t, "add", "npm")
	repo.git(t, "commit", "-q", "-m", "add the npm package")

	subdirectory := *repo
	subdirectory.dir = repo.path("npm/cli/src/commands")
	write(t, subdirectory.path("index.ts"), "export {}\n")

	expect(t, subdirectory.publish(t, approveKey), cli.ExitOK, "pushed v0.2.0")
	expectEqual(t, nestedManifest, read(t, repo.path(nestedManifest)),
		strings.Replace(manifest, "0.1.0", "0.2.0", 1))
	expectEqual(t, manifestName, read(t, repo.path(manifestName)), manifest)
}

func TestConfiguredManifestIsBumpedFromASubdirectory(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	repo.nestManifest(t)

	subdirectory := *repo
	subdirectory.dir = repo.path("src")
	write(t, subdirectory.path("index.ts"), "export {}\n")

	expect(t, subdirectory.publish(t, approveKey), cli.ExitOK,
		"version: 0.1.0 => 0.2.0", "pushed v0.2.0")
	expectEqual(
		t,
		"bump commit",
		repo.git(t, "show", "--format=", "--name-only", "HEAD"),
		nestedManifest,
	)
	expectEqual(t, nestedManifest, read(t, repo.path(nestedManifest)),
		strings.Replace(manifest, "0.1.0", "0.2.0", 1))
	expectEqual(
		t,
		"tagged commit",
		repo.remoteGit(t, "rev-list", "-n1", "v0.2.0"),
		repo.git(t, "rev-parse", "HEAD"),
	)
}

func TestAFreshRepositoryStartsAtOne(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	fresh := &repository{
		dir:     filepath.Join(filepath.Dir(repo.dir), "fresh"),
		remote:  filepath.Join(filepath.Dir(repo.dir), "fresh.git"),
		bin:     repo.bin,
		environ: repo.environ,
	}
	fresh.gitIn(t, filepath.Dir(repo.dir), "init", "-q", "--bare", "-b", "main", fresh.remote)
	fresh.gitIn(t, filepath.Dir(repo.dir), "init", "-q", "-b", "main", fresh.dir)
	fresh.git(t, "remote", "add", "origin", fresh.remote)
	fresh.git(t, "config", "branch.main.remote", "origin")
	fresh.git(t, "config", "branch.main.merge", "refs/heads/main")
	write(t, fresh.path("hello.sh"), "echo hello\n")

	result := fresh.publish(t, approveKey)

	expect(t, result, cli.ExitOK, "version: 1.0.0\n")

	if strings.Contains(result.Stderr, "to bump") {
		t.Errorf("offered a bump without a version:\n%s", result.Stderr)
	}

	expectEqual(t, "remote log", fresh.remoteGit(t, "log", "--format=%s", "main"), feature)
	expectEqual(
		t,
		"tagged commit",
		fresh.remoteGit(t, "rev-list", "-n1", "v1.0.0"),
		fresh.git(t, "rev-parse", "HEAD"),
	)
}

func TestALargeDiffIsTruncatedWithASummary(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	write(t, repo.path("big.txt"), strings.Repeat("a", 300_000))

	expect(t, repo.publish(t, escapeKey), cli.ExitNegative)

	sent := read(t, filepath.Join(repo.bin, "stdin"))
	if len(sent) > 101_000 ||
		!strings.Contains(sent, "auth.ts |") ||
		!strings.Contains(sent, "big.txt |") ||
		!strings.HasSuffix(sent, "\n[diff truncated to 100000 bytes]\n") {
		t.Errorf(
			"sent %d bytes, starting %q and ending %q",
			len(sent),
			sent[:200],
			sent[len(sent)-80:],
		)
	}
}

func TestHelpWorksOutsideARepository(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	repo.dir = t.TempDir()

	expect(
		t,
		repo.publish(t, "", "--help"),
		cli.ExitOK,
		"--provider",
		"--model",
		"--bump",
		"--stage",
		"--yes",
	)
}

func TestAnAgentWithYesGetsTheResultAsJSON(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	repo.environ = append(repo.environ, "CLAUDECODE=1")

	result := repo.publish(t, "", "--yes")

	expect(t, result, cli.ExitOK)
	expectEqual(t, "stdout", result.Stdout,
		`{"commit":"`+feature+`","version":"0.2.0","tag":"v0.2.0"}`+"\n")
}

func TestCommands(t *testing.T) {
	t.Parallel()

	if err := clitest.Check(command.New()); err != nil {
		t.Error(err)
	}
}

type interruption struct {
	moment string
	cancel context.CancelFunc
	stderr bytes.Buffer
}

func (i *interruption) Write(text []byte) (int, error) {
	n, err := i.stderr.Write(text)

	if strings.Contains(i.stderr.String(), i.moment) {
		i.cancel()
	}

	return n, err
}

func (r *repository) interruptAt(t *testing.T, moment string, args ...string) clitest.Result {
	t.Helper()

	return r.interruptAfter(t, 0, moment, args...)
}

func (r *repository) interruptAfter(
	t *testing.T,
	delay time.Duration,
	moment string,
	args ...string,
) clitest.Result {
	t.Helper()

	stdin, writer := io.Pipe()

	t.Cleanup(func() { _ = writer.Close() })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var stdout bytes.Buffer

	stderr := &interruption{moment: moment, cancel: func() { time.AfterFunc(delay, cancel) }}

	env := r.env(stdin)
	env.Args = args
	env.Stdout = &stdout
	env.Stderr = stderr

	code := cli.Run(ctx, command.New(), env)

	return clitest.Result{Code: code, Stdout: stdout.String(), Stderr: stderr.stderr.String()}
}

func TestAnInterruptionRestoresStagingAndSaysNothing(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name   string
		writer string
		moment string
	}{
		{name: "prompt", writer: stub, moment: prompted},
		{
			name: "provider that fails when interrupted",
			writer: "#!/bin/sh\ntrap 'exit 1' INT\necho thinking >&2\n" +
				"while :; do :; done\n",
			moment: "thinking\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			repo := newRepository(t)
			write(t, filepath.Join(repo.bin, "claude"), test.writer)
			write(t, repo.path("notes.md"), "one\n")
			repo.git(t, "add", "notes.md")
			write(t, repo.path("notes.md"), "one\ntwo\n")

			before := repo.git(t, "status", "--porcelain")

			result := repo.interruptAt(t, test.moment, "--stage")

			expect(t, result, cli.ExitInterrupted, test.moment)
			expectEqual(t, "stdout", result.Stdout, "")
			expectEqual(t, "status", repo.git(t, "status", "--porcelain"), before)
			expectEqual(t, "staged notes.md", repo.git(t, "show", ":notes.md"), "one")

			if strings.Contains(result.Stderr, "publish:") {
				t.Errorf("reported the interruption:\n%s", result.Stderr)
			}
		})
	}
}

func TestAnInterruptionAfterTheChangeCommitIsReported(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ name, hook, error string }{
		{name: "commit", hook: "post-commit", error: "HEAD moved to "},
		{
			name: "push",
			hook: "pre-push",
			error: "release v0.2.0 stopped after the change commit, " +
				"before the push was confirmed: interrupted\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			repo := newRepository(t)
			write(t, repo.path(".git/hooks/"+test.hook), "#!/bin/sh\necho waiting >&2\n"+
				"while kill -0 $PPID 2>/dev/null; do sleep 0.05; done\n")

			expect(t, repo.interruptAt(t, "waiting\n", "--yes"), cli.ExitInterrupted,
				"\npublish: "+test.error)
			expectEqual(t, "status", repo.git(t, "status", "--porcelain"), "")
			expectEqual(t, "remote log", repo.remoteGit(t, "log", "--format=%s", "main"), initial)
		})
	}
}

func TestAPushThatFailsSaysWhereTheReleaseStopped(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	write(t, filepath.Join(repo.remote, "hooks", "pre-receive"), "#!/bin/sh\nexit 1\n")

	expect(t, repo.publish(t, approveKey), cli.ExitFailed,
		"\npublish: release v0.2.0 stopped after the change commit, "+
			"before the push was confirmed: git push -q --atomic origin "+
			"HEAD:refs/heads/main refs/tags/v0.2.0: exit status 1\n")
	expectEqual(t, "log", repo.git(t, "log", "--format=%s"),
		"chore: bump to 0.2.0\n"+feature+"\n"+initial)
	expectEqual(t, "remote log", repo.remoteGit(t, "log", "--format=%s", "main"), initial)
}

func TestAPushInterruptedBeforePublishIsReported(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	wrapper := filepath.Join(repo.bin, "git")
	write(t, wrapper, strings.Replace(read(t, wrapper), "\n",
		"\n[ \"$1\" = push ] && echo waiting >&2 && kill -INT $$\n", 1))

	result := repo.interruptAfter(t, 30*time.Millisecond, "waiting\n", "--yes")

	expect(t, result, cli.ExitInterrupted,
		"\npublish: release v0.2.0 stopped after the change commit, "+
			"before the push was confirmed: git push -q --atomic origin "+
			"HEAD:refs/heads/main refs/tags/v0.2.0: signal: interrupt\n")
}

func TestARestoreThatFailsIsReported(t *testing.T) {
	t.Parallel()

	const (
		locks  = "#!/bin/sh\ntouch .git/index.lock\n"
		answer = "cat \"$STUB_DIR/output\"\n"
	)

	for _, test := range []struct {
		name   string
		writer string
		run    func(t *testing.T, repo *repository) clitest.Result
		code   int
		before string
	}{
		{
			name:   "after a failure",
			writer: locks + "exit 1\n",
			run:    pressing(approveKey),
			code:   cli.ExitFailed,
			before: "claude: exit status 1\n",
		},
		{
			name:   "after escape",
			writer: locks + answer,
			run:    pressing(escapeKey),
			code:   cli.ExitFailed,
			before: "Cancelled.\n",
		},
		{
			name:   "after ctrl-c",
			writer: locks + answer,
			run:    pressing(interruptKey),
			code:   cli.ExitFailed,
		},
		{
			name:   "after a signal",
			writer: locks + answer,
			run: func(t *testing.T, repo *repository) clitest.Result {
				t.Helper()

				return repo.interruptAt(t, prompted)
			},
			code: cli.ExitInterrupted,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			repo := newRepository(t)
			write(t, filepath.Join(repo.bin, "claude"), test.writer)

			index := repo.git(t, "write-tree")

			result := test.run(t, repo)

			expect(t, result, test.code, "\npublish: "+test.before+
				"restore the staging area: git read-tree -i -m "+index+": exit status 128\n")
		})
	}
}

func pressing(keys string) func(t *testing.T, repo *repository) clitest.Result {
	return func(t *testing.T, repo *repository) clitest.Result {
		t.Helper()

		return repo.publish(t, keys)
	}
}

func TestASecondInterruptionThatStopsTheRestoreIsReported(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	index := repo.git(t, "write-tree")
	wrapper := filepath.Join(repo.bin, "git")
	write(t, wrapper, strings.Replace(read(t, wrapper), "\n",
		"\n[ \"$1\" = read-tree ] && kill -INT $$\n", 1))

	expect(t, repo.interruptAt(t, prompted), cli.ExitInterrupted,
		"\npublish: restore the staging area: git read-tree -i -m "+index+": signal: interrupt\n")
}
