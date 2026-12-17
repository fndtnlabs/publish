package semver_test

import (
	"cmp"
	"testing"

	"github.com/fndtnlabs/publish/internal/semver"
)

func TestParseRejectsInvalidVersions(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"", "1.0", "v1.0.0", "1.08.0", "01.0.0", "1.0.0-", "1.0.0-beta..1", "1.0.0-alpha.007",
		"1.0.0+build",
	} {
		if version, ok := semver.Parse(text); ok {
			t.Errorf("Parse(%q) = %v, want it rejected", text, version)
		}
	}
}

func TestParseKeepsTheText(t *testing.T) {
	t.Parallel()

	for _, text := range []string{"0.0.0", "1.10.0", "1.0.0-alpha9", "1.0.0-0.3.7", "1.0.0-x-y.z"} {
		version, ok := semver.Parse(text)
		if !ok || version.String() != text {
			t.Errorf("Parse(%q) = %v, %v, want %q", text, version, ok, text)
		}
	}
}

const (
	major      = "1.0.0"
	release    = "0.1.0"
	prerelease = "0.1.0-alpha.3"
)

func TestBump(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		from  string
		level semver.Level
		want  string
	}{
		{from: release, level: semver.Major, want: major},
		{from: release, level: semver.Minor, want: "0.2.0"},
		{from: release, level: semver.Patch, want: "0.1.1"},
		{from: "1.2.3", level: semver.Minor, want: "1.3.0"},
		{from: prerelease, level: semver.Major, want: major},
		{from: prerelease, level: semver.Minor, want: release},
		{from: prerelease, level: semver.Patch, want: release},
		{from: "1.0.0-alpha.3", level: semver.Major, want: major},
		{from: "1.0.1-rc.1", level: semver.Minor, want: "1.1.0"},
		{from: "0.1.0-alpha.0", level: semver.Prerelease, want: "0.1.0-alpha.1"},
		{from: "1.0.0-alpha9", level: semver.Prerelease, want: "1.0.0-alpha9.0"},
		{from: "1.0.0-alpha.1.beta", level: semver.Prerelease, want: "1.0.0-alpha.2.beta"},
		{from: "1.0.0-beta-2", level: semver.Prerelease, want: "1.0.0-beta-2.0"},
		{from: "1.0.0-rc.9", level: semver.Prerelease, want: "1.0.0-rc.10"},
	} {
		version, ok := semver.Parse(test.from)
		if !ok {
			t.Fatalf("Parse(%q) failed", test.from)
		}

		if got := version.Bump(test.level).String(); got != test.want {
			t.Errorf("%s bumped %s = %s, want %s", test.from, test.level, got, test.want)
		}
	}
}

func TestCompareFollowsPrecedence(t *testing.T) {
	t.Parallel()

	ascending := []string{
		"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2",
		"1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.1.0", "1.10.0", "2.0.0-0", "2.0.0",
	}

	for leftRank, leftText := range ascending {
		for rightRank, rightText := range ascending {
			left, _ := semver.Parse(leftText)
			right, _ := semver.Parse(rightText)

			if got, want := left.Compare(right), cmp.Compare(leftRank, rightRank); got != want {
				t.Errorf("%s compared with %s = %d, want %d", leftText, rightText, got, want)
			}
		}
	}
}
