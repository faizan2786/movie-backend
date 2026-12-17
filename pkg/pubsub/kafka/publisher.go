package kafka

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync/atomic"

	"github.com/confluentinc/confluent-kafka-go/v2/kafka"
	"github.com/faizan2786/movie-backend/pkg/pubsub"
)

// compile time check for [pubsub.Publisher] interface implementation
var _ pubsub.Publisher = (*Publisher)(nil)

// Publisher is a [pubsub.Publisher] backed by a single Kafka producer.
//
// It is safe for concurrent use: Publish and Flush may be called from multiple
// goroutines. Close must only be called once all other calls have returned;
// Publish and Flush return [pubsub.ErrPublisherClosed] after Close.
type Publisher struct {
	producer *kafka.Producer
	closed   atomic.Bool
}

// NewPublisher creates a Publisher connected to brokers.
func NewPublisher(brokers []string) (*Publisher, error) {
	cfg := &kafka.ConfigMap{
		"bootstrap.servers":  strings.Join(brokers, ","),
		"enable.idempotence": true,

		// enable message delivery reports
		// (used to handle per message delivery errors)
		"go.delivery.reports": true,
	}

	p, err := kafka.NewProducer(cfg)
	if err != nil {
		return nil, fmt.Errorf("NewProducer: %w", err)
	}

	pub := &Publisher{producer: p}

	// This is required so that producer.Events() channel is drained
	// and producer.Flush() doesn't fail due to Kafka errors from previous attempts.
	pub.drainEvents()

	return pub, nil
}

// drainEvents consumes any messages delivered on [kafka.Producer].Events() channel
// in a separate goroutine and logs error events and undelivered messages.
//
// The goroutine exits as soon as producer is closed (i.e. [Publisher.Close] is called).
func (p *Publisher) drainEvents() {
	go func() {
		for e := range p.producer.Events() {
			switch ev := e.(type) {
			case *kafka.Message:
				// handle failed message deliveries (i.e. messages with TopicPartition.Error set)
				if err := ev.TopicPartition.Error; err != nil {
					log.Printf("kafka: message to topic %q not delivered: %v", *ev.TopicPartition.Topic, err)
				}
			case kafka.Error:
				// handle kafka client errors
				log.Printf("kafka producer client error: %v", ev)
			}
		}
	}()
}

// Publish implements [pubsub.Publisher]. The message is queued for asynchronous
// delivery; use [Publisher.Flush] to manually flush and wait.
//
// A message that ultimately fails to be delivered (e.g. after retries are exhausted)
// is logged internally and dropped.
func (p *Publisher) Publish(ctx context.Context, msg *pubsub.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.closed.Load() {
		return pubsub.ErrPublisherClosed
	}
	return p.producer.Produce(fromBrokerMessage(msg), nil)
}

// Flush implements [pubsub.Publisher]. It blocks until all buffered messages
// are delivered, ctx is done, or 3s pass if ctx has no deadline.
func (p *Publisher) Flush(ctx context.Context) error {
	if p.closed.Load() {
		return pubsub.ErrPublisherClosed
	}
	return p.flush(ctx)
}

func (p *Publisher) flush(ctx context.Context) error {
	timeout, err := timeoutFromContext(ctx)
	if err != nil {
		return err
	}

	if n := p.producer.Flush(int(timeout.Milliseconds())); n > 0 {
		return fmt.Errorf("%d messages still unflushed", n)
	}
	return nil
}

// Close implements [pubsub.Publisher]. It flushes pending messages and releases the
// producer, even if the flush fails. Calling Close more than once has no effect.
//
// If ctx is already done when Close is called, it is replaced with a fresh context
// bounded by [maxBlockDuration] so the final flush can still run.
func (p *Publisher) Close(ctx context.Context) error {
	// proceed only if producer is not yet closed (i.e. p.closed is false)
	if !p.closed.CompareAndSwap(false, true) {
		return nil
	}

	log.Println("closing kafka producer...")

	ctx, cancel := shutdownContext(ctx)
	defer cancel()

	err := p.flush(ctx)
	p.producer.Close()

	if err != nil {
		return fmt.Errorf("flushing: %w", err)
	}
	return nil
}

func fromBrokerMessage(msg *pubsub.Message) *kafka.Message {
	return &kafka.Message{
		TopicPartition: kafka.TopicPartition{Topic: &msg.Topic, Partition: kafka.PartitionAny},
		Value:          msg.Value,
		Key:            msg.Key,
		Timestamp:      msg.Timestamp,
	}
}
