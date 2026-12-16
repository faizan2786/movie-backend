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

// emptyFetchSleep is a time to wait after an empty fetch (i.e. when a Fetch() returns no messages)
const emptyFetchSleep = 1 * time.Second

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
			time.Sleep(emptyFetchSleep)
			continue
		}

		// process the message
		//log.Printf("rating event: %s\n", string(msg.Value))
		if err := i.process(ctx, msg); err != nil {
			return returnOnError(ctx, err)
		}

		// commit
		sub.Commit(ctx)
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
	if !errors.Is(err, ctx.Err()) {
		if i.dlq == nil {
			log.Printf("can not process message: %s; error=%s", msg.Value, err)
			err = nil
		} else {
			log.Printf("dead-lettering message: %+v; processing_error =%s", msg, err)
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
		if err := i.ctrl.PutRating(ctx, r); err == nil {
			return nil
		}

		// exit, in case of permanent failures
		if errors.Is(err, controller.ErrEmptyID) || errors.Is(err, ctx.Err()) {
			break
		}

		// on other failures, wait before next try
		if j < i.opts.NumRetries {
			time.Sleep(i.opts.InitialBackoff * (2 << j))
		}
	}

	return err
}

func returnOnError(ctx context.Context, err error) error {
	// return with no error, if context was cancelled
	if errors.Is(err, ctx.Err()) {
		return nil
	} else {
		return err
	}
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
