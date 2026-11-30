package pubsub

import (
	"context"
	"time"
)

type Message struct {
	Topic     string
	Key       []byte
	Value     []byte
	Timestamp time.Time
}

// Broker is a message broker.
type Broker interface {
	Publisher
	Subscriber
}

// Publisher publish messages to a [Broker].
type Publisher interface {
	// Publish publishes a message to a topic asynchronously.
	Publish(ctx context.Context, msg Message) error

	// Flush flush any buffered messages to a [Broker]. This is a blocking call.
	Flush(ctx context.Context) error

	// Close closes the publisher. It flushes messages (if any). This is a blocking call.
	Close(ctx context.Context) error
}

// Subscriber subscribes to a topic and fetch messages.
type Subscriber interface {
	// Subscribe subscribes to a topic. Calling it on an already subscribed topic have no effect.
	Subscribe(topic string) error

	// Unsubscribe leaves a subscription (if it exists).
	Unsubscribe(ctx context.Context, topic string) error

	// Fetch fetches a next message from subscribed topics.
	// If no message arrives before the wait ends, it returns (nil, nil).
	Fetch(ctx context.Context) (*Message, error)

	// Commit manually acknowledges fetched messages (across all subscriptions) to the broker.
	// This is a blocking call.
	Commit(ctx context.Context) error

	// Close closes the Subscriber. It commits messages (if any). This is a blocking call.
	Close(ctx context.Context) error
}
