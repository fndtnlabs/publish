# publish

Sends the staged diff to an AI CLI, proposes a Conventional Commit message and the next version, then commits, tags `v<version>` and pushes after you approve.

## Install

```sh
go install github.com/fndtnlabs/publish/cmd/publish@latest
```

publish needs Go 1.27 to build, and `git`, a signed-in `claude` (default), `codex` or `gemini` CLI, and a branch with an upstream to run.

## Usage

```sh
git add src/auth.ts
publish
```

```text
commit: feat(auth.ts): add jwt signing
version: 1.4.2 => 1.5.0

enter to approve
esc to cancel
m to bump major
p to bump patch
```

- Nothing staged: everything is staged.
- Version: from the manifest, else the highest `vX.Y.Z` or `vX.Y.Z-prerelease` tag, else `1.0.0`. A prerelease such as `0.1.0-alpha.0` bumps to `0.1.0-alpha.1`; `r` returns to that bump.
- Manifest: the file that `git config publish.manifest` names from the repository root, such as `npm/cli/package.json`, else `package.json` in the current directory. A configured manifest that does not exist is an error.
- With a manifest, the bump goes in a separate `chore: bump to <version>` commit.
- Cancelling or any failure before the commit leaves staging as it was.

Options, such as `--yes`, `--bump`, `--provider` and `--model`: `publish --help`.

> [!IMPORTANT]
> The staged diff, up to 100,000 bytes, is sent to the provider, which runs without tools.

## License

[MIT](LICENSE)
