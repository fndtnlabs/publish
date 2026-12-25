# publish

`publish` is a Go CLI that turns the staged diff into a pushed release: an AI CLI (`claude`, `codex` or `gemini`) proposes the Conventional Commit, the user approves it and the next version, and the commit and its `v<version>` tag are pushed atomically. `command` is its one public package, which other programs mount as a subcommand.

## Commands

- Finish only when `task ready` passes.

## Architecture

- Staging is never lost: `Publish` in `internal/release/release.go` calls `record` before anything touches the index, and from there until `commitChange` succeeds every failure, cancellation and interruption returns through `restore`. `restore` puts the index back only while HEAD is where `record` found it, because after a commit the old index would stage the deletion of what was committed, and only while the index holds what `stage` left in it, because other sessions stage in the same folder. An empty `staged` says that `git add` may or may not have run.
- What is approved is what is released: `checkUnchanged` runs last before the commit and refuses when the upstream, HEAD or the index is not the one the diff was read from, and `checkRemote` refuses a push that the remote would reject, because a release that stops after its commit is left to a person.
- `findUpstream` accepts another branch as the destination only with `push.default=upstream`, the setting with which `git push` accepts it.
- A clean-up that fails is never hidden: return its error through `cleanup.Join`. `restore` gives the text of git's error and does not wrap it, because `cli` prints nothing for an error that holds a child ended by a signal.
- After an interruption return `ctx.Err()`, not the error of the child: a child may catch the interrupt and exit with 1, which `cli` would print as a failure. Once a commit exists, join a text that says where the release stopped and its cause with `%w: %w`: `cli` prints a join, and waits for the signal that ended the child.
- An edit of the manifest is never overwritten: `bumpedManifest` reads the file again on each call, first after the approval, so that a release that cannot be bumped stops before the commit, and then when the bump is written, because a person or a hook may have edited it in between.
- A provider receives only the diff, on stdin, and its CLI starts locked down (no tools, or a read-only sandbox); give a new provider its own file, a line in `providers`, whose first is the default, the equivalent flags and a test that checks them.

## Conventions

- Decode JSON with `encoding/json/v2`, because a provider answer must fail on trailing values, duplicate names and keys that match only case-insensitively.

## Testing

- A fix starts with a test that fails without it.
- Tests run real `git` against a bare remote in a temporary folder and replace only the AI CLI, with a shell stub that records its arguments and stdin.

## References

- `../GO_ARCHITECTURE.md`: the standard of every fndtn Go repository, kept in the folder that holds them. Read it before writing Go here.
