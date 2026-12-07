package kafka

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/confluentinc/confluent-kafka-go/v2/kafka"
	"github.com/faizan2786/movie-backend/pkg/pubsub"
)

const maxBlockDuration = 3 * time.Second

// compile time check for [pubsub.Broker] interface implementation
var _ pubsub.Broker = (*Kafka)(nil)

// Kafka is a [pubsub.Broker] backed by a single Kafka producer and consumer.
//
// It is not safe for concurrent use.
type Kafka struct {
	producer      *kafka.Producer
	consumer      *kafka.Consumer
	subscriptions map[string]bool // list of active subscriptions

	// lastMsg is the most recent message returned by [Kafka.Fetch]
	lastMsg *kafka.Message
}

// New creates a Kafka broker connected to brokers. consumerID is used as the
// consumer group ID. Only offsets of messages marked as processed via
// [Kafka.Commit] are committed to the broker.
func New(brokers []string, consumerID string) (*Kafka, error) {
	// create a producer
	pConfig := &kafka.ConfigMap{
		"bootstrap.servers":   strings.Join(brokers, ","),
		"enable.idempotence":  true,
		"go.delivery.reports": false,
	}

	p, err := kafka.NewProducer(pConfig)
	if err != nil {
		return nil, fmt.Errorf("NewProducer: %w", err)
	}

	// create a consumer
	cConfig := &kafka.ConfigMap{
		"bootstrap.servers": strings.Join(brokers, ","),
		"group.id":          consumerID,
		"auto.offset.reset": "earliest",

		// automatically commit stored offsets (periodically) in the background
		"enable.auto.commit": true,

		// don't automatically mark offsets to commit on a fetch
		// (Commit can be called to mark them manually after processing)
		"enable.auto.offset.store": false,
	}

	c, err := kafka.NewConsumer(cConfig)
	if err != nil {
		p.Close()
		return nil, fmt.Errorf("NewConsumer: %w", err)
	}

	kafka := &Kafka{
		producer:      p,
		consumer:      c,
		subscriptions: map[string]bool{},
	}

	// listen producer event channels for Kafka errors
	// This is required so that producer.Events() channel is drained
	// and producer.Flush() doesn't fail due to Kafka errors from previous attempts.
	kafka.drainProducerEvents()

	return kafka, nil
}

// drainProducerEvents consumes any messages delivered on [kafka.Producer].Events() channel
// in a separate goroutine and logs error events.
//
// The goroutine exits as soon as producer is closed (i.e. [Kafka.Close] is called).
func (k *Kafka) drainProducerEvents() {
	go func() {
		for e := range k.producer.Events() {
			if err, ok := e.(kafka.Error); ok {
				log.Printf("kafka producer error: %v", err)
			}
		}
	}()
}

// Close implements [pubsub.Broker]. It flushes pending messages, commits
// offsets marked by [Kafka.Commit]. Resources are always released, even if flush or commit fails.
//
// If ctx is already done when Close is called (e.g. ctx is cancelled by a shutdown
// signal followed by a deferred Close), it is replaced with a fresh context bounded
// by maxBlockDuration so the final flush and commit can still run.
func (k *Kafka) Close(ctx context.Context) error {

	// since ctx is often already cancelled at shutdown,
	// use a fresh context if the passed context is already cancelled
	// so a final flush and commit can still run with maxBlockDuration.
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), maxBlockDuration)
		defer cancel()
	}

	var flushErr, commitErr, closeErr error

	// flush & close the producer
	if err := k.Flush(ctx); err != nil {
		flushErr = fmt.Errorf("flushing: %w", err)
	}
	k.producer.Close()

	// commit already-stored (marked) offsets & close the consumer
	if err := k.commitStored(ctx); err != nil {
		commitErr = fmt.Errorf("committing: %w", err)
	}
	if err := k.consumer.Close(); err != nil {
		closeErr = fmt.Errorf("closing consumer: %w", err)
	}

	return errors.Join(flushErr, commitErr, closeErr)
}

// commitStored synchronously commits offsets previously stored by [Kafka.Commit].
// It does not store any new offsets.
func (k *Kafka) commitStored(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	tp, err := k.consumer.Commit()

	// ErrNoOffset means there are no stored offsets to commit
	if kerr, ok := errors.AsType[kafka.Error](err); ok {
		if kerr.Code() == kafka.ErrNoOffset {
			return nil
		}
	}

	if err != nil {
		return err
	}

	for _, p := range tp {
		// skip partitions with no offsets
		if p.Offset == kafka.OffsetInvalid {
			continue
		}
		log.Printf("successfully committed offset %v for topic %q partition %d\n", p.Offset, *p.Topic, p.Partition)
	}
	return nil
}

// Publish implements [pubsub.Broker]. The message is queued for asynchronous
// delivery; use [Kafka.Flush] to manually flush and wait.
//
// Delivery reports are disabled, so a message that ultimately fails to be
// delivered (e.g. after retries are exhausted) is dropped silently.
func (k *Kafka) Publish(ctx context.Context, msg pubsub.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return k.producer.Produce(fromBrokerMessage(&msg), nil)
}

// Flush implements [pubsub.Broker]. It blocks until all buffered messages
// are delivered, ctx is done, or 3s pass if ctx has no deadline.
func (k *Kafka) Flush(ctx context.Context) error {
	timeout, err := timeoutFromContext(ctx)
	if err != nil {
		return err
	}

	if n := k.producer.Flush(int(timeout.Milliseconds())); n > 0 {
		return fmt.Errorf("%d messages still unflushed", n)
	}
	return nil
}

// Subscribe implements [pubsub.Broker].
func (k *Kafka) Subscribe(topic string) error {
	if k.subscriptions[topic] {
		return nil
	}

	// build subscription list with the existing + new topic
	k.subscriptions[topic] = true
	var topics []string
	for t := range k.subscriptions {
		topics = append(topics, t)
	}

	if err := k.consumer.SubscribeTopics(topics, nil); err != nil {
		delete(k.subscriptions, topic)
		return err
	}
	return nil
}

// Fetch implements [pubsub.Broker]. It waits for the next message until
// ctx's deadline, or for 3s if ctx has none.
// If no message arrives after the wait, it returns (nil, nil).
func (k *Kafka) Fetch(ctx context.Context) (*pubsub.Message, error) {
	timeout, err := timeoutFromContext(ctx)
	if err != nil {
		return nil, err
	}

	msg, err := k.consumer.ReadMessage(timeout)

	// log but do not return any non-fatal Kafka errors
	if kerr, ok := errors.AsType[kafka.Error](err); ok && !kerr.IsFatal() {
		// a Kafka timeout error on ReadMessage indicates no new messsages were received
		// which is not a real error
		if !kerr.IsTimeout() {
			log.Printf("fetch: %s", err)
		}
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	k.lastMsg = msg
	return toBrokerMessage(msg), nil
}

// Commit implements [pubsub.Broker]. It stores the offset of the message most
// recently returned by [Kafka.Fetch], which marks it (and all earlier messages
// in its partition) for commit. A Fetch that times out or errors does not
// change any previously marked message.
//
// It does not block: stored offsets are committed to the broker periodically
// in the background, and on [Kafka.Close].
func (k *Kafka) Commit(_ context.Context) error {
	if k.lastMsg == nil {
		return nil
	}

	if _, err := k.consumer.StoreMessage(k.lastMsg); err != nil {
		return fmt.Errorf("storing offset: %w", err)
	}
	return nil
}

// Unsubscribe implements [pubsub.Broker].
func (k *Kafka) Unsubscribe(ctx context.Context, topic string) error {
	if !k.subscriptions[topic] {
		return nil
	}

	// prepare a list of remaining subscriptions
	var topics []string
	for t := range k.subscriptions {
		if t == topic {
			continue
		}
		topics = append(topics, t)
	}

	if len(topics) == 0 {
		// unsubscribe from all if no topics remain
		if err := k.consumer.Unsubscribe(); err != nil {
			return fmt.Errorf("unsubscribe: %w", err)
		}
	} else {
		// subscribe to remaining topics
		if err := k.consumer.SubscribeTopics(topics, nil); err != nil {
			return fmt.Errorf("subscribe remaining: %w", err)
		}
	}

	delete(k.subscriptions, topic)
	return nil
}

func toBrokerMessage(msg *kafka.Message) *pubsub.Message {
	return &pubsub.Message{
		Topic:     *msg.TopicPartition.Topic,
		Value:     msg.Value,
		Key:       msg.Key,
		Timestamp: msg.Timestamp,
	}
}

func fromBrokerMessage(msg *pubsub.Message) *kafka.Message {
	return &kafka.Message{
		TopicPartition: kafka.TopicPartition{Topic: &msg.Topic, Partition: kafka.PartitionAny},
		Value:          msg.Value,
		Key:            msg.Key,
		Timestamp:      msg.Timestamp,
	}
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
