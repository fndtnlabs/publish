package release

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/fndtnlabs/publish/internal/cleanup"
	"github.com/fndtnlabs/publish/internal/semver"
)

const (
	defaultManifest = "package.json"
	manifestKey     = "publish.manifest"
)

type currentVersion struct {
	current  *semver.Version
	manifest *manifestLocation
}

type manifestLocation struct {
	top        string
	path       string
	configured bool
}

func readVersion(ctx context.Context, repo *repository) (*currentVersion, error) {
	location, err := locateManifest(ctx, repo)
	if err != nil {
		return nil, err
	}

	manifest, err := location.read()

	switch {
	case errors.Is(err, fs.ErrNotExist) && !location.configured:
		err = location.checkAbove()
		if err != nil {
			return nil, err
		}

		return versionOfTags(ctx, repo)
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("%s names %s, which does not exist", manifestKey, location.path)
	case err != nil:
		return nil, err
	}

	current, err := manifestVersion(manifest)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", location.path, err)
	}

	return &currentVersion{current: &current, manifest: location}, nil
}

func locateManifest(ctx context.Context, repo *repository) (*manifestLocation, error) {
	folders, err := repo.output(ctx, "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		return nil, err
	}

	top, prefix, _ := strings.Cut(folders, "\n")

	path, configured, err := repo.query(ctx, "config", "--get", manifestKey)
	if err != nil {
		return nil, err
	}

	if !configured {
		return &manifestLocation{top: top, path: prefix + defaultManifest}, nil
	}

	if path == "" {
		return nil, errors.New(manifestKey + " is empty")
	}

	return &manifestLocation{top: top, path: path, configured: true}, nil
}

func (l *manifestLocation) read() ([]byte, error) {
	root, err := os.OpenRoot(l.top)
	if err != nil {
		return nil, err
	}

	manifest, err := root.ReadFile(l.path)

	return manifest, cleanup.Join(err, root.Close())
}

func (l *manifestLocation) checkAbove() error {
	for folder := filepath.Dir(l.path); folder != "."; {
		folder = filepath.Dir(folder)
		above := &manifestLocation{top: l.top, path: filepath.Join(folder, defaultManifest)}

		manifest, err := above.read()
		if err != nil {
			continue
		}

		if _, err := manifestVersion(manifest); err == nil {
			return fmt.Errorf("%s does not exist, but %s does and has the version: "+
				"run publish in its folder, or \"git config %s %s\" to use it from every folder",
				l.path, above.path, manifestKey, above.path)
		}
	}

	return nil
}

func (l *manifestLocation) pathspec() string {
	return ":(top)" + l.path
}

func versionOfTags(ctx context.Context, repo *repository) (*currentVersion, error) {
	tags, err := repo.output(ctx, "tag", "--list", "v*")
	if err != nil {
		return nil, err
	}

	var latest *semver.Version

	for tag := range strings.Lines(tags) {
		version, ok := semver.Parse(strings.TrimPrefix(strings.TrimSpace(tag), "v"))
		if !ok || latest != nil && version.Compare(*latest) <= 0 {
			continue
		}

		latest = &version
	}

	return &currentVersion{current: latest}, nil
}

func manifestVersion(manifest []byte) (semver.Version, error) {
	var fields struct {
		Version string `json:"version"`
	}

	if err := json.Unmarshal(manifest, &fields); err != nil {
		return semver.Version{}, err
	}

	version, ok := semver.Parse(fields.Version)
	if !ok {
		return semver.Version{}, fmt.Errorf(
			"version '%s' is not X.Y.Z or X.Y.Z-prerelease", fields.Version,
		)
	}

	return version, nil
}

func (v *currentVersion) checkManifest(ctx context.Context, repo *repository) error {
	if v.manifest == nil {
		return nil
	}

	tracked, err := repo.output(ctx, "ls-files", "--", v.manifest.pathspec())
	if err != nil {
		return err
	}

	if tracked == "" {
		return fmt.Errorf("%s is not tracked by git", v.manifest.path)
	}

	_, clean, err := repo.query(ctx, "diff", "--quiet", "--", v.manifest.pathspec())
	if err != nil {
		return err
	}

	if !clean {
		return fmt.Errorf("%s has unstaged changes", v.manifest.path)
	}

	return nil
}

func (v *currentVersion) bumpedManifest(
	ctx context.Context,
	repo *repository,
	next semver.Version,
) ([]byte, error) {
	if v.manifest == nil {
		return nil, nil
	}

	if err := v.checkManifest(ctx, repo); err != nil {
		return nil, err
	}

	manifest, err := v.manifest.read()
	if err != nil {
		return nil, err
	}

	current := v.current.String()
	key := regexp.MustCompile(`"version"\s*:\s*"` + regexp.QuoteMeta(current) + `"`)

	for _, match := range key.FindAllIndex(manifest, -1) {
		start := match[1] - len(current) - 1
		bumped := slices.Concat(manifest[:start], []byte(next.String()), manifest[match[1]-1:])

		written, err := manifestVersion(bumped)
		if err == nil && written == next {
			return bumped, nil
		}
	}

	return nil, fmt.Errorf("%s has no version string to replace", v.manifest.path)
}
