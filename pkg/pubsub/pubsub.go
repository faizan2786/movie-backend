// Package pubsub defines broker-agnostic interfaces for publishing messages to,
// and consuming messages from, a message broker.
package pubsub

import (
	"context"
	"errors"
	"time"
)

// ErrPublisherClosed is returned by [Publisher] methods called after [Publisher.Close].
var ErrPublisherClosed = errors.New("pubsub: publisher is closed")

// Message is a message published to, or fetched from, a message broker topic.
type Message struct {
	Topic     string
	Key       []byte
	Value     []byte
	Timestamp time.Time
}

// Publisher publishes messages to a message broker.
type Publisher interface {
	// Publish publishes a message to a topic asynchronously.
	// It returns [ErrPublisherClosed] if called after Close.
	Publish(ctx context.Context, msg *Message) error

	// Flush flushes any buffered messages to the broker. This is a blocking call.
	// It returns [ErrPublisherClosed] if called after Close.
	Flush(ctx context.Context) error

	// Close closes the publisher. It flushes messages (if any). This is a blocking call.
	Close(ctx context.Context) error
}

// Subscriber subscribes to topics and fetches messages from them.
type Subscriber interface {
	// Subscribe subscribes to a topic. Calling it on an already subscribed topic has no effect.
	Subscribe(topic string) error

	// Unsubscribe leaves a subscription (if it exists).
	Unsubscribe(ctx context.Context, topic string) error

	// Fetch fetches the next message from the subscribed topics.
	// If no message arrives before the wait ends, it returns (nil, nil).
	//
	// A Fetch that returns no message or returns an error does not change
	// any marked messages for subsequent commits.
	Fetch(ctx context.Context) (*Message, error)

	// Commit marks every message fetched so far as processed.
	// Implementations may send the acknowledgement to the broker asynchronously.
	Commit(ctx context.Context) error

	// Close closes the Subscriber. It commits any messages marked by Commit
	// to the broker. Messages fetched but not committed may be redelivered.
	// This is a blocking call.
	Close(ctx context.Context) error
}
