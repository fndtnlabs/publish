<div align="center">
  <h1>publish</h1>
  <p>Commit, version, tag, and push a release in one step.</p>
</div>

**publish** turns a staged diff into a release. It asks an AI CLI for a **Conventional Commit message**, proposes the next semantic version, and after you approve pushes the commit and its `v<version>` tag together.

## Getting Started

Requirements: macOS or Linux, Go 1.27 or later, `git`, and a signed-in [Claude Code](https://github.com/anthropics/claude-code) (`claude`, the default), [Codex](https://github.com/openai/codex) (`codex`), or [Gemini CLI](https://github.com/google-gemini/gemini-cli) (`gemini`).

```sh
go install github.com/fndtnlabs/publish/cmd/publish@latest
```

Then, on a branch whose upstream has the same name:

```sh
git add src/auth.ts
publish
```

`publish` prints the staged files, the proposed commit, the version change, and the branch it pushes to, then waits for a key:

```text
 src/auth.ts | 12 ++++++++++++
 1 file changed, 12 insertions(+)

commit: feat(auth.ts): add jwt signing
version: 1.4.2 => 1.5.0
push: origin/main

enter to approve
esc to cancel
m to bump major
p to bump patch
```

<kbd>Enter</kbd> commits the change, tags `v1.5.0`, and pushes the branch and the tag together. <kbd>Esc</kbd>, or any failure before the commit, leaves the staging area as it was. When something else stages, commits, or switches the branch before you approve, `publish` commits nothing and keeps what is staged.

A branch created from `origin/main` has `main` as its upstream. `publish` refuses to push it there, as `git push` does by default: give the branch its own upstream with `git push -u origin <branch>`, or allow it with `git config push.default upstream`.

> [!CAUTION]
> The staged diff, up to 100,000 bytes, is sent to the provider, which runs without tools or, for Codex, in a read-only sandbox.

## Usage

Stage everything and publish without asking:

```sh
publish --stage --yes
```

Propose a patch release and let Codex write the message:

```sh
publish --bump patch --provider codex
```

An AI agent, or a run without a terminal, has nobody to press a key: without `--yes`, `publish` prints the proposal, publishes nothing, and exits with status 1. An agent gets the result as JSON:

```json
{"commit":"feat(auth.ts): add jwt signing","version":"1.5.0","tag":"v1.5.0"}
```

The proposal goes to stderr and only the result to stdout. The exit status is `0` when the release is pushed, `1` when it was not approved, `2` when something failed, and `130` when it was interrupted.

The version comes from the manifest, else from the highest `vX.Y.Z` or `vX.Y.Z-prerelease` tag, else it is `1.0.0`. The manifest is `package.json` in the current directory, else in the nearest folder above, up to the repository root, that has one with a version. The repository can name another file, from its root, for every folder:

```sh
git config publish.manifest npm/cli/package.json
```

With a manifest, the bump goes in a separate `chore: bump to <version>` commit, which gets the tag. A prerelease such as `0.1.0-alpha.0` bumps to `0.1.0-alpha.1`.

## Options

| Flag | Default | Description |
| --- | --- | --- |
| `--stage` | Off | Stages all changes first. Also happens when nothing is staged. |
| `--yes` | Off | Publishes the proposal without asking. |
| `--bump <level>` | `prerelease` for a prerelease version, otherwise `minor` | Version level to propose: `major`, `minor`, `patch`, or `prerelease`. |
| `--provider <name>` | `claude` | AI CLI that writes the message: `claude`, `codex`, or `gemini`. |
| `--model <model>` | `haiku`, `gpt-6-luna`, or `flash-lite`, by provider | Model the AI CLI uses. |
| `--json` | On for an AI agent | Prints the result as JSON. |
| `-h`, `--help` | | Prints the help. |

## Development

Requirements: Go, [Task](https://taskfile.dev), [golangci-lint](https://golangci-lint.run), [yq](https://github.com/mikefarah/yq), and curl, at the versions that [ci](https://github.com/fndtnlabs/ci#getting-started) names.

| Command | Description |
| --- | --- |
| `task ready` | Runs `lint`, `test`, and `build` |
| `task fmt` | Applies the golangci-lint formatters |
| `task build` | Writes the executable to `dist/publish` |

## Documentation

[AGENTS.md](AGENTS.md) describes what a release must never lose and the conventions of the code.

## License

[MIT](LICENSE) © Lucas Castro
