package pubsub

import (
	"context"
	"time"
)

// Message is a message published to, or fetched from, a [Broker] topic.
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

// Publisher publishes messages to a [Broker].
type Publisher interface {
	// Publish publishes a message to a topic asynchronously.
	Publish(ctx context.Context, msg Message) error

	// Flush flushes any buffered messages to the [Broker]. This is a blocking call.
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
	Fetch(ctx context.Context) (*Message, error)

	// Commit marks the most recently fetched message as processed.
	// A Fetch that returns no message or an error does not change previously marked message.
	// Implementations may send the acknowledgement to the broker asynchronously.
	Commit(ctx context.Context) error

	// Close closes the Subscriber. It commits any messages marked by Commit
	// to the broker. Messages fetched but not committed may be redelivered.
	// This is a blocking call.
	Close(ctx context.Context) error
}
