package pubsub

import (
	"context"
	"time"
)

type Message struct {
	Topic     string
	Key       []byte
	Value     []byte
	Headers   map[string][]byte
	Timestamp time.Time
}

// Broker is a message broker.
type Broker interface {
	Publisher
	Subscriber
	Close() error
}

// Publisher publish messages to a [Broker].
type Publisher interface {
	// Publish publishes a message to a topic asynchronously.
	Publish(ctx context.Context, msg Message) error

	// Flush flush any buffered messages to a [Broker]. This is a blocking call.
	Flush(ctx context.Context) error
}

// Subscriber subscribes to a topic and fetch messages.
type Subscriber interface {
	// Subscribe subscribes to a topic. Calling it on an already subscribed topic have no effect.
	Subscribe(ctx context.Context, topic string) error

	// Fetch fetches a next message from subscribed topics.
	Fetch(ctx context.Context) (Message, error)

	// Commit allows to manually acknowledge fetched messages to a [Broker].
	// This is a blocking call.
	Commit(ctx context.Context, msg Message) error

	// Unsubscribe leaves a subscription (if any).
	Unsubscribe(ctx context.Context, topic string) error
}
