// Package semver parses semantic versions without build metadata and computes the next one.
package semver

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Level string

const (
	Major      Level = "major"
	Minor      Level = "minor"
	Patch      Level = "patch"
	Prerelease Level = "prerelease"
)

type Version struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
}

const (
	number     = `(0|[1-9][0-9]*)`
	identifier = `(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)`
)

var syntax = regexp.MustCompile(
	`^` + number + `\.` + number + `\.` + number +
		`(?:-(` + identifier + `(?:\.` + identifier + `)*))?$`,
)

func Levels() []string {
	return []string{string(Major), string(Minor), string(Patch), string(Prerelease)}
}

func Parse(text string) (Version, bool) {
	parts := syntax.FindStringSubmatch(text)
	if parts == nil {
		return Version{}, false
	}

	major, majorErr := strconv.Atoi(parts[1])
	minor, minorErr := strconv.Atoi(parts[2])
	patch, patchErr := strconv.Atoi(parts[3])

	if majorErr != nil || minorErr != nil || patchErr != nil {
		return Version{}, false
	}

	return Version{Major: major, Minor: minor, Patch: patch, Prerelease: parts[4]}, true
}

func (v Version) String() string {
	release := strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Patch)
	if v.Prerelease == "" {
		return release
	}

	return release + "-" + v.Prerelease
}

func (v Version) Compare(other Version) int {
	release := cmp.Or(
		cmp.Compare(v.Major, other.Major),
		cmp.Compare(v.Minor, other.Minor),
		cmp.Compare(v.Patch, other.Patch),
	)
	if release != 0 {
		return release
	}

	if v.Prerelease == other.Prerelease {
		return 0
	}

	if v.Prerelease == "" {
		return 1
	}

	if other.Prerelease == "" {
		return -1
	}

	return slices.CompareFunc(
		strings.Split(v.Prerelease, "."),
		strings.Split(other.Prerelease, "."),
		compareIdentifiers,
	)
}

func compareIdentifiers(left, right string) int {
	leftNumeric := strings.Trim(left, "0123456789") == ""
	rightNumeric := strings.Trim(right, "0123456789") == ""

	if leftNumeric && rightNumeric {
		return cmp.Or(cmp.Compare(len(left), len(right)), strings.Compare(left, right))
	}

	if leftNumeric {
		return -1
	}

	if rightNumeric {
		return 1
	}

	return strings.Compare(left, right)
}

func (v Version) Bump(level Level) Version {
	if level == Prerelease {
		v.Prerelease = nextPrerelease(v.Prerelease)

		return v
	}

	position := slices.Index([]Level{Major, Minor, Patch}, level)
	if position < 0 {
		return v
	}

	parts := []int{v.Major, v.Minor, v.Patch}
	lower := parts[position+1:]

	if v.Prerelease == "" || slices.ContainsFunc(lower, func(part int) bool { return part != 0 }) {
		parts[position]++
	}

	clear(lower)

	return Version{Major: parts[0], Minor: parts[1], Patch: parts[2]}
}

func nextPrerelease(prerelease string) string {
	if prerelease == "" {
		return "0"
	}

	identifiers := strings.Split(prerelease, ".")
	for index, id := range slices.Backward(identifiers) {
		if strings.Trim(id, "0123456789") != "" {
			continue
		}

		value, err := strconv.Atoi(id)
		if err != nil {
			continue
		}

		identifiers[index] = strconv.Itoa(value + 1)

		return strings.Join(identifiers, ".")
	}

	return prerelease + ".0"
}
