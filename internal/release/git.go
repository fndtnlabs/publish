package release

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/fndtnlabs/cli/process"
)

type repository struct {
	process process.Runner
}

type staging struct {
	head   string
	before string
	staged string
}

func (r *repository) output(ctx context.Context, args ...string) (string, error) {
	out, err := r.process.Command(ctx, "git", args...).Output()

	switch {
	case err == nil:
		return strings.TrimRight(string(out), "\n"), nil
	case ctx.Err() != nil:
		return "", ctx.Err()
	default:
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
}

func (r *repository) query(ctx context.Context, args ...string) (string, bool, error) {
	answer, err := r.output(ctx, args...)

	exit, failed := errors.AsType[*exec.ExitError](err)
	if failed && exit.ExitCode() == 1 {
		return "", false, nil
	}

	return answer, err == nil, err
}

func (r *repository) head(ctx context.Context) (string, error) {
	head, _, err := r.query(ctx, "rev-parse", "-q", "--verify", "HEAD")

	return head, err
}

func (r *repository) record(ctx context.Context) (staging, error) {
	index, err := r.output(ctx, "write-tree")
	if err != nil {
		return staging{}, fmt.Errorf("record the staging area: %w", err)
	}

	head, err := r.head(ctx)
	if err != nil {
		return staging{}, err
	}

	return staging{head: head, before: index, staged: index}, nil
}

func (r *repository) restore(ctx context.Context, area staging) error {
	ctx = context.WithoutCancel(ctx)

	head, err := r.head(ctx)
	if err == nil && head != area.head {
		return fmt.Errorf("HEAD moved to %s, which publish did not push: "+
			"the staging area stays as it is", head)
	}

	if err == nil && area.staged != area.before {
		err = r.unstage(ctx, area)
	}

	if err != nil {
		return fmt.Errorf("restore the staging area: %v", err)
	}

	return nil
}

func (r *repository) unstage(ctx context.Context, area staging) error {
	if area.staged != "" {
		unchanged, err := r.hasStaged(ctx, area.staged)
		if err != nil {
			return err
		}

		if !unchanged {
			return fmt.Errorf("it changed while publish ran, so it stays as it is, "+
				"with what publish staged: \"git read-tree -i -m %s\" brings back the one from before",
				area.before)
		}
	}

	_, err := r.output(ctx, "read-tree", "-i", "-m", area.before)

	return err
}

func (r *repository) hasStaged(ctx context.Context, tree string) (bool, error) {
	_, unchanged, err := r.query(ctx, "diff-index", "--cached", "--quiet", tree)

	return unchanged, err
}

func (r *repository) contains(ctx context.Context, commit string) (bool, error) {
	_, known, err := r.query(ctx, "rev-parse", "-q", "--verify", commit+"^{commit}")
	if err != nil || !known {
		return false, err
	}

	_, contained, err := r.query(ctx, "merge-base", "--is-ancestor", commit, "HEAD")

	return contained, err
}

func (r *repository) remoteObjects(
	ctx context.Context,
	remote string,
	refs ...string,
) (map[string]string, error) {
	listed, err := r.output(ctx, append([]string{"ls-remote", remote}, refs...)...)
	if err != nil {
		return nil, err
	}

	objects := map[string]string{}

	for line := range strings.Lines(listed) {
		object, ref, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		objects[ref] = object
	}

	return objects, nil
}
