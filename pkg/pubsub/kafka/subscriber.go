package kafka

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/confluentinc/confluent-kafka-go/v2/kafka"
	"github.com/faizan2786/movie-backend/pkg/pubsub"
)

// compile time check for [pubsub.Subscriber] interface implementation
var _ pubsub.Subscriber = (*Subscriber)(nil)

// topicPartitionKey is used as map key to store last messages by its topic-partition pair.
type topicPartitionKey struct {
	topic     string
	partition int32
}

// Subscriber is a [pubsub.Subscriber] backed by a single Kafka consumer.
//
// It is NOT safe for concurrent use: use one Subscriber per goroutine. To consume in
// parallel, create several Subscribers with the same group ID; Kafka spreads the topic
// partitions across them.
type Subscriber struct {
	consumer      *kafka.Consumer
	subscriptions map[string]bool // list of active subscriptions

	// lastMsgsByPartition is the most recent message returned by [Subscriber.Fetch] per topic/partition
	lastMsgsByPartition map[topicPartitionKey]*kafka.Message
}

// NewSubscriber creates a Subscriber connected to brokers, as a member of the
// consumer group groupID. Only offsets of messages marked as processed via
// [Subscriber.Commit] are committed to the broker.
func NewSubscriber(brokers []string, groupID string) (*Subscriber, error) {
	cfg := &kafka.ConfigMap{
		"bootstrap.servers": strings.Join(brokers, ","),
		"group.id":          groupID,
		"auto.offset.reset": "earliest",

		// automatically commit stored offsets (periodically) in the background
		"enable.auto.commit": true,

		// don't automatically mark offsets to commit on a fetch
		// (Commit can be called to mark them manually after processing)
		"enable.auto.offset.store": false,
	}

	c, err := kafka.NewConsumer(cfg)
	if err != nil {
		return nil, fmt.Errorf("NewConsumer: %w", err)
	}

	return &Subscriber{
		consumer:            c,
		subscriptions:       map[string]bool{},
		lastMsgsByPartition: map[topicPartitionKey]*kafka.Message{},
	}, nil
}

// Close implements [pubsub.Subscriber]. It commits offsets marked by [Subscriber.Commit]
// and releases the consumer, even if the commit fails.
//
// If ctx is already done when Close is called, it is replaced with a fresh context
// bounded by [maxBlockDuration] so the final commit can still run.
func (s *Subscriber) Close(ctx context.Context) error {
	log.Println("closing kafka consumer...")

	ctx, cancel := shutdownContext(ctx)
	defer cancel()

	var commitErr, closeErr error

	// commit already-stored (marked) offsets & close the consumer
	if err := s.commitStored(ctx); err != nil {
		commitErr = fmt.Errorf("committing: %w", err)
	}
	if err := s.consumer.Close(); err != nil {
		closeErr = fmt.Errorf("closing consumer: %w", err)
	}

	return errors.Join(commitErr, closeErr)
}

// commitStored synchronously commits offsets previously stored by [Subscriber.Commit].
// It does not store any new offsets.
func (s *Subscriber) commitStored(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	tp, err := s.consumer.Commit()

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

// onRebalance is a [kafka.RebalanceCb] callback that handles RevokedPartitions events
// and removes revoked partitions from lastMsgsByPartition, so [Subscriber.Commit] doesn't
// try to store offsets for partitions this consumer no longer owns.
//
// It is invoked by the consumer's poll loop, i.e. synchronously on the caller's
// goroutine during [Subscriber.Fetch] or [Subscriber.Close], so it needs no locking as
// long as [Subscriber] is not used concurrently.
//
// It does not call Assign/Unassign itself; the client library does so after it returns.
func (s *Subscriber) onRebalance(_ *kafka.Consumer, ev kafka.Event) error {
	if e, ok := ev.(kafka.RevokedPartitions); ok {
		log.Printf("kafka: partitions revoked: %v", e.Partitions)

		// loop through each revoked partition
		// and remove it from the lastMsgsByPartition map
		for _, tp := range e.Partitions {
			key := getPartitionKey(tp)
			delete(s.lastMsgsByPartition, key)
		}
	}
	return nil
}

// Subscribe implements [pubsub.Subscriber].
func (s *Subscriber) Subscribe(topic string) error {
	if s.subscriptions[topic] {
		return nil
	}

	// build subscription list with the existing + new topic
	s.subscriptions[topic] = true
	var topics []string
	for t := range s.subscriptions {
		topics = append(topics, t)
	}

	if err := s.consumer.SubscribeTopics(topics, s.onRebalance); err != nil {
		delete(s.subscriptions, topic)
		return err
	}
	return nil
}

// Unsubscribe implements [pubsub.Subscriber].
func (s *Subscriber) Unsubscribe(ctx context.Context, topic string) error {
	if !s.subscriptions[topic] {
		return nil
	}

	// prepare a list of remaining subscriptions
	var topics []string
	for t := range s.subscriptions {
		if t == topic {
			continue
		}
		topics = append(topics, t)
	}

	if len(topics) == 0 {
		// unsubscribe from all if no topics remain
		if err := s.consumer.Unsubscribe(); err != nil {
			return fmt.Errorf("unsubscribe: %w", err)
		}
	} else {
		// subscribe to remaining topics
		if err := s.consumer.SubscribeTopics(topics, s.onRebalance); err != nil {
			return fmt.Errorf("subscribe remaining: %w", err)
		}
	}

	delete(s.subscriptions, topic)
	return nil
}

// Fetch implements [pubsub.Subscriber]. It waits for the next message until
// ctx's deadline, or for [maxBlockDuration] if ctx has none.
// If no message arrives after the wait, it returns (nil, nil).
func (s *Subscriber) Fetch(ctx context.Context) (*pubsub.Message, error) {
	timeout, err := timeoutFromContext(ctx)
	if err != nil {
		return nil, err
	}

	msg, err := s.consumer.ReadMessage(timeout)

	// log but do not return any non-fatal Kafka errors
	if kerr, ok := errors.AsType[kafka.Error](err); ok && !kerr.IsFatal() {
		// a Kafka timeout error on ReadMessage indicates no new messages were received
		// which is not a real error
		if !kerr.IsTimeout() {
			log.Printf("fetch: %s", err)
		}
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	// store the message as the last message for this partition
	key := getPartitionKey(msg.TopicPartition)
	s.lastMsgsByPartition[key] = msg

	return toBrokerMessage(msg), nil
}

// Commit implements [pubsub.Subscriber].
// It stores offsets for the most recent fetched messages across all partitions.
// This marks everything fetched since the last Commit as ready to commit.
// A Fetch that times out or errors does not change any previously marked message.
//
// Messages fetched from a partition that is revoked before Commit is called
// (e.g. by a consumer group rebalance), will be redelivered to the partition's new owner
// (i.e. at-least-once delivery).
//
// If storing the offset for a partition fails, the error is returned
// and that partition is retried on the next Commit.
//
// It does not block: stored offsets are committed to the broker periodically
// in the background, and on [Subscriber.Close].
func (s *Subscriber) Commit(_ context.Context) error {
	var errs error
	// store offsets for each partition and delete them from the map.
	for key, msg := range s.lastMsgsByPartition {
		if _, err := s.consumer.StoreMessage(msg); err != nil {
			errs = errors.Join(errs, fmt.Errorf("storing offset for topic-partition %v: %w", key, err))
			continue
		}
		delete(s.lastMsgsByPartition, key)
	}

	return errs
}

func toBrokerMessage(msg *kafka.Message) *pubsub.Message {
	return &pubsub.Message{
		Topic:     *msg.TopicPartition.Topic,
		Value:     msg.Value,
		Key:       msg.Key,
		Timestamp: msg.Timestamp,
	}
}

// getPartitionKey returns a map key for a topic-partition pair
func getPartitionKey(tp kafka.TopicPartition) topicPartitionKey {
	t := ""
	if tp.Topic != nil {
		t = *tp.Topic
	}

	return topicPartitionKey{
		topic:     t,
		partition: tp.Partition,
	}
}
