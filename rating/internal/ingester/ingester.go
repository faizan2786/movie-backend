// Package ingester consumes rating events from a message broker.
package ingester

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	eventmodel "github.com/faizan2786/movie-backend/pkg/model"
	"github.com/faizan2786/movie-backend/pkg/pubsub"
	"github.com/faizan2786/movie-backend/rating/internal/controller"
	"github.com/faizan2786/movie-backend/rating/pkg/model"
)

// RatingServiceController is a rating service controller for ingesting rating events.
type RatingServiceController interface {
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
	ctrl RatingServiceController
	dlq  DeadLetterStore
	opts RetryOptions
}

// RetryOptions configures retries for transient failures.
type RetryOptions struct {
	NumRetries     int           // retries after the first attempt
	InitialBackoff time.Duration // doubles after each retry
	MaxBackoff     time.Duration // upper bound for the backoff
}

// RetryOptionsWithDefaults returns the default [RetryOptions].
func RetryOptionsWithDefaults() RetryOptions {
	return RetryOptions{
		NumRetries:     4,
		InitialBackoff: 2 * time.Second,
		MaxBackoff:     60 * time.Second,
	}
}

// New returns a new [Ingester]. If dlq is nil, failed messages are logged and dropped.
func New(ctrl RatingServiceController, dlq DeadLetterStore, opts RetryOptions) *Ingester {
	return &Ingester{
		ctrl: ctrl,
		dlq:  dlq,
		opts: opts,
	}
}

// contextCancelled returns true if the context was cancelled by checking given error.
func contextCancelled(ctx context.Context, err error) bool {
	return err != nil && errors.Is(err, ctx.Err())
}

// Run consumes messages from sub until ctx is cancelled,
// committing each one once it is processed or dead-lettered.
//
// It returns nil on cancellation.
func (i *Ingester) Run(ctx context.Context, sub pubsub.Subscriber) error {
	for {
		// fetch next message
		msg, err := sub.Fetch(ctx)
		if err != nil {
			return returnOnError(ctx, err)
		}

		if msg == nil {
			continue
		}

		// process the message
		//log.Printf("rating event: %s\n", string(msg.Value))
		if err := i.process(ctx, msg); err != nil {
			return returnOnError(ctx, err)
		}

		// commit
		if err := sub.Commit(ctx); err != nil {
			log.Printf("committing: %s", err)
		}
	}
}

// process handles a rating event msg. Messages that fail are dead-lettered.
//
// It returns an error only if ctx is cancelled or
// dead-lettering fails, in which case msg should not be committed.
func (i *Ingester) process(ctx context.Context, msg *pubsub.Message) error {
	var err error

	// handle the message
	err = i.handle(ctx, msg)
	if err == nil {
		return nil
	}

	// dead-letter on non-context errors
	if !contextCancelled(ctx, err) {
		if i.dlq == nil {
			log.Printf("can not process message: %s; error=%s", msg.Value, err)
			err = nil
		} else {
			log.Printf("dead-lettering message: %s; processing_error =%s", msg.Value, err)
			err = i.dlq.Put(ctx, msg)
		}
	}
	return err
}

// handle stores a rating event message via the controller,
// retrying non-permanent failures as per [RetryOptions].
func (i *Ingester) handle(ctx context.Context, msg *pubsub.Message) error {
	var err error

	// convert the message to a RatingEvent
	e, err := RatingEventFromMsg(msg)
	if err != nil {
		return err
	}

	// check if the event type is supported
	if e.EventType != eventmodel.RatingEventTypePut {
		return fmt.Errorf("rating event type %q is not supported", e.EventType)
	}

	// convert the RatingEvent to the internal Rating model
	r, err := RatingFromEvent(e)
	if err != nil {
		return err
	}

	// store the event through the service controller (with retries)
	for j := 0; j <= i.opts.NumRetries; j++ {
		if err = i.ctrl.PutRating(ctx, r); err == nil {
			return nil
		}

		// exit, in case of context cancellations or permanent failures
		if contextCancelled(ctx, err) || errors.Is(err, controller.ErrEmptyID) || errors.Is(err, controller.ErrInvalidValue) {
			return err
		}

		// on other failures, wait before next try
		if j < i.opts.NumRetries {
			backoff := i.opts.InitialBackoff * (1 << j)
			backoff = min(backoff, i.opts.MaxBackoff) // cap to max. backoff time

			// wait while respecting context
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
				continue
			}
		}
	}

	return err
}

func returnOnError(ctx context.Context, err error) error {
	// if context was cancelled, return no error
	if contextCancelled(ctx, err) {
		return nil
	}
	return err
}

// RatingFromEvent converts [model.Rating] from given [eventmodel.RatingEvent].
//
// It returns error in case of an invalid Rating.
func RatingFromEvent(e eventmodel.RatingEvent) (model.Rating, error) {
	// parse
	r := model.Rating{
		RecordType: model.RecordType(e.RecordType),
		RecordID:   model.RecordID(e.RecordID),
		UserID:     model.UserID(e.UserID),
		Value:      model.RatingValue(e.Value),
	}

	// validate...
	if r.RecordType != model.RecordTypeMovie {
		return model.Rating{}, fmt.Errorf("record type %q is not supported", r.RecordType)
	}

	if !r.Value.Validate() {
		return model.Rating{}, fmt.Errorf("%d is not a valid rating value", r.Value)
	}

	return r, nil
}
