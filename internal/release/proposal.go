package release

import (
	"errors"
	"fmt"

	"github.com/fndtnlabs/publish/internal/semver"
)

type Proposal struct {
	Message string
	Stat    string
	Current *semver.Version
	Level   semver.Level
	Target  string
}

func (p *Proposal) Next() semver.Version {
	if p.Current == nil {
		return semver.Version{Major: 1}
	}

	return p.Current.Bump(p.Level)
}

func (p *Proposal) Offers(level semver.Level) bool {
	if level == p.Level || p.Current == nil {
		return false
	}

	return level != semver.Prerelease || p.Current.Prerelease != ""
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
		return "", errors.New("a prerelease bump needs a prerelease version " +
			"such as 1.0.0-alpha.0, and there is no version")
	default:
		return "", fmt.Errorf("a prerelease bump needs a prerelease version "+
			"such as 1.0.0-alpha.0, and the version is '%s'", current)
	}
}
