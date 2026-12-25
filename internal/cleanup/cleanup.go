// Package cleanup decides which error a function returns after it undid something.
package cleanup

import (
	"context"
	"errors"
)

func Join(outcome, failure error) error {
	switch {
	case failure == nil:
		return outcome
	case outcome == nil || errors.Is(outcome, context.Canceled):
		return failure
	default:
		return errors.Join(outcome, failure)
	}
}
