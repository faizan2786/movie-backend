// Package ingester consumes rating events from a message broker.
package ingester

import (
	"context"
	"time"

	"github.com/faizan2786/movie-backend/pkg/pubsub"
	"github.com/faizan2786/movie-backend/rating/pkg/model"
)

// RatingEventController is a rating service controller for ingesting rating events.
type RatingEventController interface {
	// PutRating stores user rating by its record type and ID. It replaces the existing rating.
	//
	// It returns [controller.ErrEmptyID] if the record type, record ID or user ID is empty and
	// returns [controller.ErrInvalidValue] if the rating value is out of range.
	PutRating(ctx context.Context, r model.Rating) error
}

// DeadLetterStore stores messages that failed permanently or ran out of retries.
type DeadLetterStore interface {
	Put(ctx context.Context, msg *pubsub.Message) error
}

// Ingester consumes rating events and stores them via the controller.
type Ingester struct {
	ctrl RatingEventController
	dlq  DeadLetterStore
	opts RetryOptions
}

// RetryOptions configures retries for transient failures.
type RetryOptions struct {
	NumRetries     uint8         // retries after the first attempt
	InitialBackoff time.Duration // doubles after each retry
	MaxBackoff     time.Duration // upper bound for the backoff
}

// RetryOptionsWithDefaults returns the default [RetryOptions].
func RetryOptionsWithDefaults() RetryOptions {
	return RetryOptions{
		NumRetries:     3,
		InitialBackoff: 2 * time.Second,
		MaxBackoff:     60 * time.Second,
	}
}

// New returns a new [Ingester]. If dlq is nil, failed messages are logged and dropped.
func New(ctrl RatingEventController, dlq DeadLetterStore, opts RetryOptions) *Ingester {
	return &Ingester{
		ctrl: ctrl,
		dlq:  dlq,
		opts: opts,
	}
}

// Run consumes messages from sub until ctx is cancelled,
// committing each one once it is processed or dead-lettered.
//
// It returns nil on cancellation.
func (i *Ingester) Run(ctx context.Context, sub pubsub.Subscriber) error {
	return nil
}

// handle processes a rating event msg, retrying non-permanent failures as set in [RetryOptions].
// Messages that still fail are dead-lettered.
//
// It returns an error only if ctx is
// cancelled or dead-lettering fails, in which case msg should not be committed.
func (i *Ingester) handle(ctx context.Context, msg *pubsub.Message) error {
	return nil
}

// process stores a rating event message via the controller.
//
// It wraps errors that retrying can't fix with [PermanentError].
func (i *Ingester) process(ctx context.Context, msg *pubsub.Message) error {
	return nil
}
