package cli_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"github.com/fndtnlabs/publish/internal/cli"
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
	untracked      = "?? auth.ts"
	initial        = "initial"
	approveKey     = "\n"
	escapeKey      = "\x1b"
	manifestName   = "package.json"
	nestedManifest = "npm/cli/package.json"
	patched        = "0.1.1"
	bumpFlag       = "--bump"
	providerFlag   = "--provider"
)

type repository struct {
	dir     string
	remote  string
	bin     string
	environ []string
}

type outcome struct {
	code   int
	stdout string
	stderr string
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
		"PATH=" + os.Getenv("PATH"),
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

	err := os.MkdirAll(filepath.Dir(path), 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(path, []byte(content), 0o700)
	if err != nil {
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

	command := exec.CommandContext(t.Context(), "git", args...)
	command.Dir = dir
	command.Env = r.environ

	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}

	return strings.TrimRight(string(out), "\n")
}

func (r *repository) remoteGit(t *testing.T, args ...string) string {
	t.Helper()

	return r.git(t, append([]string{"--git-dir", r.remote}, args...)...)
}

func (r *repository) setVersion(t *testing.T, version string) {
	t.Helper()

	write(t, r.path(manifestName), strings.Replace(manifest, "0.1.0", version, 1))
	r.git(t, "commit", "-q", "-am", "set "+version)
}

func (r *repository) command(stdin io.Reader, stdout, stderr io.Writer) *cobra.Command {
	command := cli.Command(&cli.Env{
		Dir:     r.dir,
		Environ: r.environ,
		LookPath: func(file string) (string, error) {
			path := filepath.Join(r.bin, file)

			_, err := os.Stat(path)
			if err != nil {
				return "", exec.ErrNotFound
			}

			return path, nil
		},
	})
	command.SetIn(stdin)
	command.SetOut(stdout)
	command.SetErr(stderr)

	return command
}

func (r *repository) publish(t *testing.T, input string, args ...string) outcome {
	t.Helper()

	var stdout, stderr bytes.Buffer

	command := r.command(strings.NewReader(input), &stdout, &stderr)
	command.SetArgs(append([]string{}, args...))
	code := cli.Exit(command.ExecuteContext(t.Context()), &stderr)

	return outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func expect(t *testing.T, result outcome, code int, texts ...string) {
	t.Helper()

	if result.code != code {
		t.Errorf(
			"exit code %d, want %d\nstdout:\n%s\nstderr:\n%s",
			result.code,
			code,
			result.stdout,
			result.stderr,
		)
	}

	for _, text := range texts {
		if !strings.Contains(result.stdout+result.stderr, text) {
			t.Errorf(
				"output lacks %q\nstdout:\n%s\nstderr:\n%s",
				text,
				result.stdout,
				result.stderr,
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
		"commit: "+feature+"\nversion: 0.1.0 => 0.2.0\n",
		"enter to approve\nesc to cancel\nm to bump major\np to bump patch\n",
		"pushed v0.2.0 ("+feature+")",
	)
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

	result := repo.publish(t, "", "-y")

	expect(t, result, cli.ExitOK, "commit: "+feature)

	if strings.Contains(result.stdout, "enter to approve") {
		t.Errorf("--yes asked:\n%s", result.stdout)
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
	}{
		{name: "escape", input: escapeKey, error: "publish: cancelled"},
		{name: "closed input", input: "", error: "publish: cancelled"},
		{
			name:  "provider failure",
			input: approveKey,
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				write(t, filepath.Join(repo.bin, "fail"), "")
			},
			error: "publish: write the commit message: claude: run: exit status 1",
		},
		{
			name:  "rejected commit",
			input: approveKey,
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				write(t, repo.path(".git/hooks/pre-commit"), "#!/bin/sh\nexit 1\n")
			},
			error: "publish: commit the change: git commit -q -m " + feature,
		},
		{
			name:  "tag exists",
			input: approveKey,
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "tag", "v0.2.0")
			},
			error: "publish: check tag v0.2.0: already exists\n",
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
			error: "publish: check tag v0.2.0: already exists on origin",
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

			expect(t, repo.publish(t, test.input, "--stage"), cli.ExitFailed, test.error)
			expectEqual(t, "log", repo.git(t, "log", "--format=%s"), initial)
			expectEqual(t, "status", repo.git(t, "status", "--porcelain"), before)
			expectEqual(t, "staged notes.md", repo.git(t, "show", ":notes.md"), "one")
			expectEqual(t, manifestName, read(t, repo.path(manifestName)), manifest)
		})
	}
}

type promptWatcher struct {
	mutex    sync.Mutex
	output   bytes.Buffer
	prompted chan struct{}
	once     sync.Once
}

func (w *promptWatcher) Write(data []byte) (int, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	w.output.Write(data)

	if strings.Contains(w.output.String(), "enter to approve") {
		w.once.Do(func() { close(w.prompted) })
	}

	return len(data), nil
}

func TestInterruptingThePromptRestoresStaging(t *testing.T) {
	t.Parallel()

	repo := newRepository(t)
	write(t, repo.path("notes.md"), "one\n")
	repo.git(t, "add", "notes.md")
	write(t, repo.path("notes.md"), "one\ntwo\n")

	before := repo.git(t, "status", "--porcelain")
	stdin, writer := io.Pipe()

	t.Cleanup(func() { _ = writer.Close() })

	watcher := &promptWatcher{prompted: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())

	go func() {
		<-watcher.prompted
		cancel()
	}()

	var stderr bytes.Buffer

	command := repo.command(stdin, watcher, &stderr)
	command.SetArgs([]string{"--stage"})

	code := cli.Exit(command.ExecuteContext(ctx), &stderr)

	expectEqual(t, "status", repo.git(t, "status", "--porcelain"), before)
	expectEqual(t, "staged notes.md", repo.git(t, "show", ":notes.md"), "one")

	if code != cli.ExitInterrupted {
		t.Errorf("exit code %d, want %d", code, cli.ExitInterrupted)
	}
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
			code:  cli.ExitUsage,
			error: "unknown flag: --bogus",
		},
		{
			name:  "argument",
			args:  []string{"now"},
			code:  cli.ExitUsage,
			error: `unknown command "now" for "publish"`,
		},
		{
			name:  "unsupported bump",
			args:  []string{bumpFlag, "huge"},
			code:  cli.ExitUsage,
			error: `invalid argument "huge" for "--bump" flag: not one of major, minor, patch, prerelease`,
		},
		{
			name:  "unsupported provider",
			args:  []string{providerFlag, "unknown"},
			code:  cli.ExitUsage,
			error: `invalid argument "unknown" for "-p, --provider" flag: not one of claude, codex, gemini`,
		},
		{
			name:  "missing value",
			args:  []string{providerFlag},
			code:  cli.ExitUsage,
			error: "flag needs an argument: --provider",
		},
		{
			name:  "empty value",
			args:  []string{"--bump="},
			code:  cli.ExitUsage,
			error: `invalid argument "" for "--bump" flag`,
		},
		{
			name:  "missing executable",
			args:  []string{providerFlag, "codex"},
			code:  cli.ExitFailed,
			error: "codex not found on PATH",
		},
		{
			name:  "release without prerelease",
			args:  []string{bumpFlag, "prerelease"},
			code:  cli.ExitFailed,
			error: "--bump prerelease needs a prerelease version",
		},
		{
			name: "no upstream",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "branch", "-q", "--unset-upstream")
			},
			code:  cli.ExitFailed,
			error: "branch main has no upstream",
		},
		{
			name: "nothing to commit",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "add", "auth.ts")
				repo.git(t, "commit", "-q", "-m", "auth")
			},
			code:  cli.ExitFailed,
			error: "nothing to commit",
		},
		{
			name: "unstaged package.json",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "add", "auth.ts")
				write(t, repo.path(manifestName), strings.Replace(manifest, "true", "false", 1))
			},
			code:  cli.ExitFailed,
			error: "publish: check package.json: unstaged changes",
		},
		{
			name: "configured manifest missing",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "config", "publish.manifest", nestedManifest)
			},
			code:  cli.ExitFailed,
			error: "publish: read the version: publish.manifest names " + nestedManifest + ", which does not exist",
		},
		{
			name: "configured manifest empty",
			setup: func(t *testing.T, repo *repository) {
				t.Helper()
				repo.git(t, "config", "publish.manifest", "")
			},
			code:  cli.ExitFailed,
			error: "publish: read the version: find the manifest: publish.manifest is empty",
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
			error: "publish: check " + nestedManifest + ": unstaged changes",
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
				"publish: read the version: package.json: version '"+version+"' is not X.Y.Z or X.Y.Z-prerelease",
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

	if strings.Contains(result.stdout, "r to bump prerelease") {
		t.Errorf("offered the level already chosen:\n%s", result.stdout)
	}

	expectEqual(
		t,
		"tagged commit",
		repo.remoteGit(t, "rev-list", "-n1", "v0.1.0-alpha.1"),
		repo.git(t, "rev-parse", "HEAD"),
	)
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

func (r *repository) nestManifest(t *testing.T) {
	t.Helper()

	write(t, r.path(nestedManifest), manifest)
	r.git(t, "rm", "-q", manifestName)
	r.git(t, "add", nestedManifest)
	r.git(t, "commit", "-q", "-m", "move package.json")
	r.git(t, "push", "-q", "origin", "main")
	r.git(t, "config", "publish.manifest", nestedManifest)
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

	if strings.Contains(result.stdout, "to bump") {
		t.Errorf("offered a bump without a version:\n%s", result.stdout)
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

	expect(t, repo.publish(t, escapeKey), cli.ExitFailed)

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
