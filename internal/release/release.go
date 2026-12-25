// Package release commits the staged changes, tags the next version and pushes both.
package release

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fndtnlabs/cli/process"

	"github.com/fndtnlabs/publish/internal/cleanup"
	"github.com/fndtnlabs/publish/internal/provider"
	"github.com/fndtnlabs/publish/internal/semver"
)

const (
	maxDiffBytes = 100_000
	manifestMode = 0o600
	branchRefs   = "refs/heads/"
	tagRefs      = "refs/tags/"
)

type Options struct {
	Process  process.Runner
	Stage    bool
	Level    semver.Level
	Provider string
	Model    string
	Approve  func(ctx context.Context, proposal *Proposal) error
}

type Release struct {
	Commit  string
	Version semver.Version
	Tag     string
}

type upstream struct {
	remote string
	ref    string
}

func (u upstream) String() string {
	return u.remote + "/" + strings.TrimPrefix(u.ref, branchRefs)
}

type publisher struct {
	options  *Options
	provider string
	repo     *repository
	target   upstream
	staging  staging
}

func Publish(ctx context.Context, options *Options) (*Release, error) {
	publishing := &publisher{
		options:  options,
		provider: cmp.Or(options.Provider, provider.Default()),
		repo:     &repository{process: options.Process},
	}

	_, err := options.Process.LookPath(publishing.provider)
	if err != nil {
		return nil, err
	}

	version, err := readVersion(ctx, publishing.repo)
	if err != nil {
		return nil, err
	}

	level, err := chooseLevel(options.Level, version.current)
	if err != nil {
		return nil, err
	}

	publishing.target, err = findUpstream(ctx, publishing.repo)
	if err != nil {
		return nil, err
	}

	publishing.staging, err = publishing.repo.record(ctx)
	if err != nil {
		return nil, err
	}

	approved, err := publishing.commitChange(ctx, version, level)
	if err != nil {
		return nil, cleanup.Join(err, publishing.repo.restore(ctx, publishing.staging))
	}

	err = publishing.push(ctx, version, approved)
	if err != nil && ctx.Err() != nil {
		err = errors.New("interrupted")
	}

	if err != nil {
		stopped := fmt.Errorf("release %s stopped after the change commit, "+
			"before the push was confirmed", approved.Tag)

		return nil, fmt.Errorf("%w: %w", stopped, err)
	}

	return approved, nil
}

func (p *publisher) commitChange(
	ctx context.Context,
	version *currentVersion,
	level semver.Level,
) (*Release, error) {
	approved, err := p.propose(ctx, version, level)
	if err != nil {
		return nil, err
	}

	err = checkTag(ctx, p.repo, approved.Tag)
	if err != nil {
		return nil, err
	}

	err = checkRemote(ctx, p.repo, p.target, approved.Tag)
	if err != nil {
		return nil, err
	}

	err = p.checkUnchanged(ctx)
	if err != nil {
		return nil, err
	}

	_, err = p.repo.output(ctx, "commit", "-q", "-m", approved.Commit)
	if err != nil {
		return nil, err
	}

	return approved, nil
}

func (p *publisher) propose(
	ctx context.Context,
	version *currentVersion,
	level semver.Level,
) (*Release, error) {
	if err := p.stage(ctx); err != nil {
		return nil, err
	}

	if err := version.checkManifest(ctx, p.repo); err != nil {
		return nil, err
	}

	diff, err := stagedDiff(ctx, p.repo)
	if err != nil {
		return nil, err
	}

	stat, err := p.repo.output(ctx, "diff", "--cached", "--stat")
	if err != nil {
		return nil, err
	}

	commit, err := provider.Ask(ctx, &provider.Request{
		Process: p.options.Process,
		Name:    p.provider,
		Model:   p.options.Model,
		Diff:    diff,
	})
	if err != nil {
		return nil, err
	}

	proposal := &Proposal{
		Message: commit.String(),
		Stat:    stat,
		Current: version.current,
		Level:   level,
		Target:  p.target.String(),
	}

	err = p.options.Approve(ctx, proposal)
	if err != nil {
		return nil, err
	}

	next := proposal.Next()

	_, err = version.bumpedManifest(ctx, p.repo, next)
	if err != nil {
		return nil, err
	}

	return &Release{Commit: proposal.Message, Version: next, Tag: "v" + next.String()}, nil
}

func (p *publisher) stage(ctx context.Context) error {
	_, nothingStaged, err := p.repo.query(ctx, "diff", "--cached", "--quiet")
	if err != nil {
		return err
	}

	if !p.options.Stage && !nothingStaged {
		return nil
	}

	p.staging.staged = ""

	_, err = p.repo.output(ctx, "add", "-A")
	if err != nil {
		return err
	}

	_, nothingStaged, err = p.repo.query(ctx, "diff", "--cached", "--quiet")
	if err != nil {
		return err
	}

	if nothingStaged {
		return errors.New("nothing to commit")
	}

	p.staging.staged, err = p.repo.output(ctx, "write-tree")

	return err
}

func (p *publisher) checkUnchanged(ctx context.Context) error {
	target, err := findUpstream(ctx, p.repo)
	if err != nil {
		return err
	}

	head, err := p.repo.head(ctx)
	if err != nil {
		return err
	}

	unchanged, err := p.repo.hasStaged(ctx, p.staging.staged)
	if err != nil {
		return err
	}

	if target != p.target || head != p.staging.head || !unchanged {
		return errors.New("the branch or the staging area changed while publish ran, " +
			"so nothing was committed: run publish again")
	}

	return nil
}

func (p *publisher) push(
	ctx context.Context,
	version *currentVersion,
	approved *Release,
) error {
	tagMessage := approved.Commit

	if version.manifest != nil {
		tagMessage = "chore: bump to " + approved.Version.String()

		if err := p.commitBump(ctx, version, approved.Version, tagMessage); err != nil {
			return err
		}
	}

	_, err := p.repo.output(ctx, "tag", "-a", approved.Tag, "-m", tagMessage)
	if err != nil {
		return err
	}

	_, err = p.repo.output(
		ctx,
		"push", "-q", "--atomic", p.target.remote, "HEAD:"+p.target.ref, tagRefs+approved.Tag,
	)

	return err
}

func (p *publisher) commitBump(
	ctx context.Context,
	version *currentVersion,
	next semver.Version,
	message string,
) error {
	bumped, err := version.bumpedManifest(ctx, p.repo, next)
	if err != nil {
		return err
	}

	file := filepath.Join(version.manifest.top, filepath.FromSlash(version.manifest.path))

	err = os.WriteFile(file, bumped, manifestMode)
	if err != nil {
		return err
	}

	_, err = p.repo.output(ctx, "commit", "-q", "-m", message, "--", version.manifest.pathspec())

	return err
}

func findUpstream(ctx context.Context, repo *repository) (upstream, error) {
	branch, isOnBranch, err := repo.query(ctx, "symbolic-ref", "-q", "--short", "HEAD")
	if err != nil {
		return upstream{}, err
	}

	if !isOnBranch {
		return upstream{}, errors.New("HEAD is detached")
	}

	remote, hasRemote, err := repo.query(ctx, "config", "branch."+branch+".remote")
	if err != nil {
		return upstream{}, err
	}

	ref, hasRef, err := repo.query(ctx, "config", "branch."+branch+".merge")
	if err != nil {
		return upstream{}, err
	}

	switch {
	case !hasRemote || !hasRef:
		return upstream{}, fmt.Errorf("branch %s has no upstream", branch)
	case remote == ".":
		return upstream{}, fmt.Errorf("branch %s tracks a branch of this repository, "+
			"not one of a remote: run \"git push -u <remote> %s\" first", branch, branch)
	default:
	}

	target := upstream{remote: remote, ref: ref}

	return target, checkBranch(ctx, repo, target, branch)
}

func checkBranch(ctx context.Context, repo *repository, target upstream, branch string) error {
	if target.ref == branchRefs+branch {
		return nil
	}

	push, _, err := repo.query(ctx, "config", "push.default")
	if err != nil || push == "upstream" {
		return err
	}

	return fmt.Errorf("branch %s would push to %s, not to a branch of its own: "+
		"run \"git push -u %s %s\" first, or \"git config push.default upstream\" to publish to %s",
		branch, target, target.remote, branch, target)
}

func stagedDiff(ctx context.Context, repo *repository) (string, error) {
	diff, err := repo.output(ctx, "diff", "--cached")
	if err != nil {
		return "", err
	}

	if len(diff) <= maxDiffBytes {
		return diff, nil
	}

	stat, err := repo.output(ctx, "diff", "--cached", "--stat")
	if err != nil {
		return "", err
	}

	diff = stat + "\n\n" + diff

	end := maxDiffBytes
	for end > 0 && !utf8.RuneStart(diff[end]) {
		end--
	}

	return diff[:end] + "\n[diff truncated to " + strconv.Itoa(maxDiffBytes) + " bytes]", nil
}

func checkTag(ctx context.Context, repo *repository, tag string) error {
	_, exists, err := repo.query(ctx, "rev-parse", "-q", "--verify", tagRefs+tag)
	if err != nil {
		return err
	}

	if exists {
		return fmt.Errorf("tag %s already exists", tag)
	}

	return nil
}

func checkRemote(ctx context.Context, repo *repository, target upstream, tag string) error {
	objects, err := repo.remoteObjects(ctx, target.remote, target.ref, tagRefs+tag)
	if err != nil {
		return err
	}

	if objects[tagRefs+tag] != "" {
		return fmt.Errorf("tag %s already exists on %s", tag, target.remote)
	}

	tip := objects[target.ref]
	if tip == "" {
		return nil
	}

	pushable, err := repo.contains(ctx, tip)
	if err != nil || pushable {
		return err
	}

	return fmt.Errorf("%s has commits that this branch lacks, so nothing was committed: "+
		"bring them in, as \"git pull\" does, and run publish again", target)
}
