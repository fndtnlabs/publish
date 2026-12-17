package cli

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fndtnlabs/publish/internal/provider"
	"github.com/fndtnlabs/publish/internal/semver"
)

const (
	defaultManifest = "package.json"
	manifestKey     = "publish.manifest"
	maxDiffBytes    = 100_000
	manifestMode    = 0o600
)

var (
	errDetached         = errors.New("HEAD is detached")
	errNoUpstream       = errors.New("no upstream")
	errNothingToCommit  = errors.New("nothing to commit")
	errManifestUnstaged = errors.New("unstaged changes")
	errManifestVersion  = errors.New("is not X.Y.Z or X.Y.Z-prerelease")
	errManifestUpdate   = errors.New("no version string to replace")
	errManifestMissing  = errors.New("does not exist")
	errManifestEmpty    = errors.New("is empty")
	errNotPrerelease    = errors.New(
		"--bump prerelease needs a prerelease version such as 1.0.0-alpha.0",
	)
	errTagExists = errors.New("already exists")
	errNotOnPath = errors.New("not found on PATH")
)

type releaseVersion struct {
	top      string
	path     string
	manifest []byte
	current  *semver.Version
	level    semver.Level
}

type manifestLocation struct {
	top        string
	path       string
	configured bool
}

type upstream struct {
	remote string
	ref    string
}

type plan struct {
	message  string
	next     semver.Version
	tag      string
	top      string
	path     string
	manifest []byte
}

type run struct {
	env     *Env
	options *options
	repo    *git
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
}

func (r *run) publish(ctx context.Context) error {
	executable, err := r.env.LookPath(r.options.provider.value)
	if err != nil {
		return fmt.Errorf("%s %w", r.options.provider.value, errNotOnPath)
	}

	version, err := r.readRelease(ctx)
	if err != nil {
		return fmt.Errorf("read the version: %w", err)
	}

	version.level, err = chooseLevel(semver.Level(r.options.bump.value), version.current)
	if err != nil {
		return fmt.Errorf("choose the bump: %w", err)
	}

	target, err := findUpstream(ctx, r.repo)
	if err != nil {
		return fmt.Errorf("find the upstream: %w", err)
	}

	index, err := r.repo.output(ctx, "write-tree")
	if err != nil {
		return fmt.Errorf("record the staging area: %w", err)
	}

	proposed, err := r.propose(ctx, executable, version)
	if err == nil {
		err = commitChange(ctx, r.repo, target.remote, proposed)
	}

	if err != nil {
		return errors.Join(err, r.restore(ctx, index))
	}

	err = r.release(ctx, target, proposed)
	if err != nil {
		return fmt.Errorf("release %s: %w", proposed.tag, err)
	}

	return nil
}

func (r *run) restore(ctx context.Context, index string) error {
	_, err := r.repo.output(context.WithoutCancel(ctx), "read-tree", index)
	if err != nil {
		return fmt.Errorf("restore the staging area: %w", err)
	}

	return nil
}

func (r *run) propose(
	ctx context.Context,
	executable string,
	version *releaseVersion,
) (*plan, error) {
	err := r.stage(ctx)
	if err != nil {
		return nil, fmt.Errorf("stage the changes: %w", err)
	}

	err = version.checkManifest(ctx, r.repo)
	if err != nil {
		return nil, fmt.Errorf("check %s: %w", version.path, err)
	}

	diff, err := stagedDiff(ctx, r.repo)
	if err != nil {
		return nil, fmt.Errorf("read the staged diff: %w", err)
	}

	commit, err := provider.Ask(ctx, &provider.Request{
		Name:   r.options.provider.value,
		Path:   executable,
		Model:  r.options.model,
		Diff:   diff,
		Env:    r.env.Environ,
		Stderr: r.stderr,
	})
	if err != nil {
		return nil, fmt.Errorf("write the commit message: %w", err)
	}

	stat, err := r.repo.output(ctx, "diff", "--cached", "--stat")
	if err != nil {
		return nil, fmt.Errorf("summarize the staged changes: %w", err)
	}

	_, _ = fmt.Fprintf(r.stdout, "\n%s\n", stat)

	offer := &proposal{message: commit.String(), current: version.current, level: version.level}

	next, err := offer.approve(ctx, r.stdin, r.stdout, r.options.yes)
	if err != nil {
		return nil, fmt.Errorf("ask for approval: %w", err)
	}

	manifest := version.manifest
	if manifest != nil {
		manifest, err = bumpManifest(manifest, version.current.String(), next)
		if err != nil {
			return nil, fmt.Errorf("update the version in %s: %w", version.path, err)
		}
	}

	return &plan{
		message:  offer.message,
		next:     next,
		tag:      "v" + next.String(),
		top:      version.top,
		path:     version.path,
		manifest: manifest,
	}, nil
}

func commitChange(ctx context.Context, repo *git, remote string, proposed *plan) error {
	err := checkTag(ctx, repo, remote, proposed.tag)
	if err != nil {
		return fmt.Errorf("check tag %s: %w", proposed.tag, err)
	}

	_, err = repo.output(ctx, "commit", "-q", "-m", proposed.message)
	if err != nil {
		return fmt.Errorf("commit the change: %w", err)
	}

	return nil
}

func (r *run) release(ctx context.Context, target upstream, proposed *plan) error {
	tagMessage := proposed.message

	if proposed.manifest != nil {
		tagMessage = "chore: bump to " + proposed.next.String()

		err := os.WriteFile(
			filepath.Join(proposed.top, filepath.FromSlash(proposed.path)),
			proposed.manifest,
			manifestMode,
		)
		if err != nil {
			return fmt.Errorf("write %s: %w", proposed.path, err)
		}

		_, err = r.repo.output(
			ctx,
			"commit", "-q", "-m", tagMessage, "--", ":(top)"+proposed.path,
		)
		if err != nil {
			return fmt.Errorf("commit the bump: %w", err)
		}
	}

	_, err := r.repo.output(ctx, "tag", "-a", proposed.tag, "-m", tagMessage)
	if err != nil {
		return fmt.Errorf("tag: %w", err)
	}

	_, err = r.repo.output(
		ctx,
		"push", "-q", "--atomic", target.remote, "HEAD:"+target.ref, "refs/tags/"+proposed.tag,
	)
	if err != nil {
		return fmt.Errorf("push: %w", err)
	}

	_, _ = fmt.Fprintf(r.stdout, "\npushed %s (%s)\n", proposed.tag, proposed.message)

	return nil
}

func (r *run) readRelease(ctx context.Context) (*releaseVersion, error) {
	location, err := locateManifest(ctx, r.repo)
	if err != nil {
		return nil, fmt.Errorf("find the manifest: %w", err)
	}

	root, err := os.OpenRoot(location.top)
	if err != nil {
		return nil, fmt.Errorf("open the repository root: %w", err)
	}

	manifest, err := root.ReadFile(location.path)
	err = errors.Join(err, root.Close())

	if errors.Is(err, fs.ErrNotExist) && !location.configured {
		current, tagErr := latestTag(ctx, r.repo)
		if tagErr != nil {
			return nil, fmt.Errorf("list the version tags: %w", tagErr)
		}

		return &releaseVersion{current: current}, nil
	}

	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf(
			"%s names %s, which %w", manifestKey, location.path, errManifestMissing,
		)
	}

	if err != nil {
		return nil, fmt.Errorf("read %s: %w", location.path, err)
	}

	current, err := manifestVersion(manifest)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", location.path, err)
	}

	return &releaseVersion{
		top:      location.top,
		path:     location.path,
		manifest: manifest,
		current:  &current,
	}, nil
}

func locateManifest(ctx context.Context, repo *git) (manifestLocation, error) {
	location, err := repo.output(ctx, "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		return manifestLocation{}, fmt.Errorf("find the repository root: %w", err)
	}

	top, prefix, _ := strings.Cut(location, "\n")

	path, err := repo.output(ctx, "config", "--get", manifestKey)

	exit, failed := errors.AsType[*exec.ExitError](err)
	if failed && exit.ExitCode() == 1 {
		return manifestLocation{top: top, path: prefix + defaultManifest}, nil
	}

	if err != nil {
		return manifestLocation{}, fmt.Errorf("read %s: %w", manifestKey, err)
	}

	if path == "" {
		return manifestLocation{}, fmt.Errorf("%s %w", manifestKey, errManifestEmpty)
	}

	return manifestLocation{top: top, path: path, configured: true}, nil
}

func latestTag(ctx context.Context, repo *git) (*semver.Version, error) {
	tags, err := repo.output(ctx, "tag", "--list", "v*")
	if err != nil {
		return nil, fmt.Errorf("list tags: %w", err)
	}

	var latest *semver.Version

	for tag := range strings.Lines(tags) {
		version, ok := semver.Parse(strings.TrimPrefix(strings.TrimSpace(tag), "v"))
		if !ok || latest != nil && version.Compare(*latest) <= 0 {
			continue
		}

		latest = &version
	}

	return latest, nil
}

func chooseLevel(requested semver.Level, current *semver.Version) (semver.Level, error) {
	prerelease := current != nil && current.Prerelease != ""

	switch {
	case requested == "" && prerelease:
		return semver.Prerelease, nil
	case requested == "":
		return semver.Minor, nil
	case requested != semver.Prerelease || prerelease:
		return requested, nil
	case current == nil:
		return "", fmt.Errorf("%w, and there is no version", errNotPrerelease)
	default:
		return "", fmt.Errorf("%w, and the version is '%s'", errNotPrerelease, current)
	}
}

func manifestVersion(manifest []byte) (semver.Version, error) {
	var fields struct {
		Version string `json:"version"`
	}

	err := json.Unmarshal(manifest, &fields)
	if err != nil {
		return semver.Version{}, fmt.Errorf("parse: %w", err)
	}

	version, ok := semver.Parse(fields.Version)
	if !ok {
		return semver.Version{}, fmt.Errorf("version '%s' %w", fields.Version, errManifestVersion)
	}

	return version, nil
}

func findUpstream(ctx context.Context, repo *git) (upstream, error) {
	branch, err := repo.output(ctx, "symbolic-ref", "-q", "--short", "HEAD")
	if err != nil {
		return upstream{}, errDetached
	}

	remote, remoteErr := repo.output(ctx, "config", "branch."+branch+".remote")
	ref, refErr := repo.output(ctx, "config", "branch."+branch+".merge")

	if remoteErr != nil || refErr != nil {
		return upstream{}, fmt.Errorf("branch %s has %w", branch, errNoUpstream)
	}

	return upstream{remote: remote, ref: ref}, nil
}

func (r *run) stage(ctx context.Context) error {
	nothingStaged, err := r.repo.succeeds(ctx, "diff", "--cached", "--quiet")
	if err != nil {
		return fmt.Errorf("inspect the index: %w", err)
	}

	if !r.options.stage && !nothingStaged {
		return nil
	}

	_, err = r.repo.output(ctx, "add", "-A")
	if err != nil {
		return fmt.Errorf("add every change: %w", err)
	}

	nothingStaged, err = r.repo.succeeds(ctx, "diff", "--cached", "--quiet")
	if err != nil {
		return fmt.Errorf("inspect the index: %w", err)
	}

	if nothingStaged {
		return errNothingToCommit
	}

	return nil
}

func (r *releaseVersion) checkManifest(ctx context.Context, repo *git) error {
	if r.manifest == nil {
		return nil
	}

	clean, err := repo.succeeds(ctx, "diff", "--quiet", "--", ":(top)"+r.path)
	if err != nil {
		return fmt.Errorf("inspect the worktree: %w", err)
	}

	if !clean {
		return errManifestUnstaged
	}

	return nil
}

func stagedDiff(ctx context.Context, repo *git) (string, error) {
	diff, err := repo.output(ctx, "diff", "--cached")
	if err != nil {
		return "", fmt.Errorf("diff: %w", err)
	}

	if len(diff) <= maxDiffBytes {
		return diff, nil
	}

	stat, err := repo.output(ctx, "diff", "--cached", "--stat")
	if err != nil {
		return "", fmt.Errorf("summarize: %w", err)
	}

	diff = stat + "\n\n" + diff

	end := maxDiffBytes
	for end > 0 && !utf8.RuneStart(diff[end]) {
		end--
	}

	return diff[:end] + "\n[diff truncated to " + strconv.Itoa(maxDiffBytes) + " bytes]", nil
}

func bumpManifest(manifest []byte, current string, next semver.Version) ([]byte, error) {
	key := regexp.MustCompile(`"version"\s*:\s*"` + regexp.QuoteMeta(current) + `"`)

	match := key.FindIndex(manifest)
	if match == nil {
		return nil, errManifestUpdate
	}

	start := match[1] - len(current) - 1
	bumped := slices.Concat(manifest[:start], []byte(next.String()), manifest[match[1]-1:])

	written, err := manifestVersion(bumped)
	if err != nil || written != next {
		return nil, errManifestUpdate
	}

	return bumped, nil
}

func checkTag(ctx context.Context, repo *git, remote, tag string) error {
	exists, err := repo.succeeds(ctx, "rev-parse", "-q", "--verify", "refs/tags/"+tag)
	if err != nil {
		return fmt.Errorf("look up the local tag: %w", err)
	}

	if exists {
		return errTagExists
	}

	remoteTag, err := repo.output(ctx, "ls-remote", "--tags", remote, "refs/tags/"+tag)
	if err != nil {
		return fmt.Errorf("could not reach %s: %w", remote, err)
	}

	if remoteTag != "" {
		return fmt.Errorf("%w on %s", errTagExists, remote)
	}

	return nil
}
