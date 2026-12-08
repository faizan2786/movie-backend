// Package kafka implements [pubsub.Publisher] and [pubsub.Subscriber] for Kafka
// using the confluent-kafka-go client.
//
// A [Publisher] is safe for concurrent use and is meant to be shared, e.g. one per process.
//
// A [Subscriber] is NOT safe for concurrent use: use one per goroutine. To consume in
// parallel, run several Subscribers with the same group ID; Kafka spreads the topic
// partitions across them.
package kafka

import (
	"context"
	"time"
)

const maxBlockDuration = 3 * time.Second

// shutdownContext returns ctx unchanged if it is not done yet. Otherwise it returns a
// fresh context bounded by maxBlockDuration, so final flushes and commits can still run
// when Close is called after ctx was cancelled (e.g. by a shutdown signal followed by a
// deferred Close).
func shutdownContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx.Err() == nil {
		return ctx, func() {}
	}
	return context.WithTimeout(context.WithoutCancel(ctx), maxBlockDuration)
}

// timeoutFromContext returns the time remaining until ctx's deadline, or
// maxBlockDuration if ctx has no deadline or is more than maxBlockDuration.
// If ctx is already done or its deadline has passed, it returns an error.
func timeoutFromContext(ctx context.Context) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	timeout := maxBlockDuration

	if t, ok := ctx.Deadline(); ok {
		timeout = min(time.Until(t), maxBlockDuration)

		// The deadline has passed, but ctx's internal timer may not have
		// fired yet. Hence, timeout can be 0 but ctx.Err() may still be nil.
		// Wait for it so the error we return always matches ctx.Err().
		if timeout <= 0 {
			<-ctx.Done()
			return 0, ctx.Err()
		}
	}

	return timeout, nil
}
