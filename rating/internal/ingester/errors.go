package ingester

import (
	"errors"
	"fmt"
)

var (
	// errPermanent marks errors that retrying can't fix.
	errPermanent = errors.New("non-retryable error")
)

// PermanentError wraps err as a permanent error. It returns nil if err is nil.
func PermanentError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", err, errPermanent)
}
