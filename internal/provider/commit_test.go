package provider_test

import (
	"testing"

	"github.com/fndtnlabs/publish/internal/provider"
)

func TestCommitLeavesOutAnEmptyScope(t *testing.T) {
	t.Parallel()

	commit := provider.Commit{Type: "chore", Message: "tidy up"}
	if got := commit.String(); got != "chore: tidy up" {
		t.Errorf("commit = %q", got)
	}
}
