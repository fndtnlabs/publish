# publish

`publish` sends the staged diff to an AI CLI (claude, codex or gemini), shows the Conventional Commit it proposes and the next version, and after approval commits, tags `v<version>` and pushes both atomically. It is the Go port of the `publi.sh` script.

## Principles

- Staging is never lost: `publish` records the index with `git write-tree` before it stages anything and restores it with `git read-tree` on every failure, cancellation or interruption until the change commit exists, and reports a restore that fails.
- Child processes are stopped with `os.Interrupt` through `exec.Cmd.Cancel`, bounded by `WaitDelay`, never killed outright: a killed git leaves `.git/index.lock` behind and every later git command, the restore included, fails.
- The change commit holds the diff and the bump commit only the manifest (`git config publish.manifest`, else `package.json`); without a manifest there is no bump commit and the tag goes on the change commit.
- The manifest changes only in its version string: the bump splices the new version into the original bytes, then parses the result to check it.
- The provider runs without tools and sees only the diff: claude with `--safe-mode --tools ""`, codex with `--sandbox read-only`, gemini with a policy that denies every tool.

## Commands

- Finish only when `task ready` passes.
- The shared tasks (`lint-config`, `fmt`, `lint`, `test`, `ready`) come from the `fndtnlabs/ci` release that `Taskfile.yml` includes, pinned by its checksum; the Taskfile adds `build`.
- `.golangci.yml` is generated: `task lint-config` merges that release's `base.yml` with `.golangci.local.yml`, and `lint` and `fmt` run it first. Change the local file, never the generated one, and commit both.
- `GOWORK=off` is set by the Taskfile, because the parent folder's `go.work` does not list this module; set it yourself for bare `go` commands.
- One test: `GOWORK=off go test -run '^TestName$' ./internal/<package>`.

## Architecture

| What | Where |
| --- | --- |
| The command for the `publish` binary and for programs that mount it, such as `fndtn` | `command` |
| Flags, the publishing flow, git, the key prompt, output and exit codes | `internal/cli` |
| Running each AI CLI and validating the commit it returns | `internal/provider` |
| Parsing and bumping versions | `internal/semver` |

- Layers import downward only: `cli` → `provider`, `semver`. depguard enforces it, and allows only the modules it lists: add a new dependency to `.golangci.local.yml`.
- `internal/cli` takes its environment (`cli.Env`: directory, process environment, `LookPath`) as parameters and its streams from cobra (`InOrStdin`, `OutOrStdout`, `ErrOrStderr`), so tests drive it in-process with `SetIn`, `SetOut` and `SetErr`, and a parent command such as `fndtn` passes its own.
- `--bump` and `--provider` are `pflag.Value` choices: cobra rejects any other value as a usage error before `RunE` runs, and completes the allowed ones.
- A key is read in raw mode only when stdin is a terminal; otherwise one byte at a time, so tests pipe keys in.

## Conventions

- Follow `../GO_ARCHITECTURE.md`. Internal packages carry only their one-line package comment; no other comments.
- Every function wraps an error it returns from another function with what it was doing (`fmt.Errorf("stage the changes: %w", err)`), so the printed chain reads from the step down to the cause; errors a user can act on are sentinels at the bottom of that chain. `wrapcheck.report-internal-errors` enforces it.
- Cancelling and interrupting are outcomes, not failures: they are `exitError` values that `finish` finds anywhere in the chain, so they print without the steps above them.
- JSON goes through `encoding/json/v2`, which rejects trailing values, duplicate names and case-insensitive matches that the provider answers must not rely on.

## Testing

- `internal/cli` tests run real git against a bare remote in a temporary folder, with `GIT_CONFIG_GLOBAL=/dev/null`, and stub the provider with a shell script that records its arguments and stdin in `$STUB_DIR`.
- `internal/provider` tests stub each CLI the same way and check the arguments, the files it is given and its answer.
- Tests write executable stubs and read the files they wrote, which is why `.golangci.local.yml` excludes gosec's G204, G304 and G306 in `_test.go` files.
