package cleanup_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/fndtnlabs/publish/internal/cleanup"
)

func TestJoin(t *testing.T) {
	t.Parallel()

	outcome, failure := errors.New("push: rejected"), errors.New("restore: locked")

	for _, test := range []struct {
		name    string
		outcome error
		failure error
		want    string
	}{
		{name: "undone", outcome: outcome, want: "push: rejected"},
		{name: "failed after success", failure: failure, want: "restore: locked"},
		{
			name:    "failed after a failure",
			outcome: outcome,
			failure: failure,
			want:    "push: rejected\nrestore: locked",
		},
		{
			name:    "failed after an interruption",
			outcome: fmt.Errorf("claude: %w", context.Canceled),
			failure: failure,
			want:    "restore: locked",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got := cleanup.Join(test.outcome, test.failure)
			if got == nil || got.Error() != test.want {
				t.Errorf("Join(%v, %v) = %v, want %q", test.outcome, test.failure, got, test.want)
			}
		})
	}
}
