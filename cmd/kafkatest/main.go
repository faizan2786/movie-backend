package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/faizan2786/movie-backend/pkg/model"
	"github.com/faizan2786/movie-backend/pkg/pubsub"
	"github.com/faizan2786/movie-backend/pkg/pubsub/kafka"
)

const (
	BrokerAddr = "127.0.0.1" // "localhost"

	Topic      = "ratings"
	ProviderID = "test-producer"
	ConsumerID = "test-consumer"

	EventVersion    = 1
	RecordTypeMovie = "movies"

	consumerBatchSize = 1
	consumerTimeout   = 100
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {

	var consume bool
	flag.BoolVar(&consume, "consume", false, "use for consuming messages from Kafka instead of producing")
	flag.BoolVar(&consume, "C", false, "use for consuming messages from Kafka instead of producing")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop)

	if consume {
		cID := ConsumerID // + "-" + uuid.New().String() // generate a unique consumer ID
		sub, err := kafka.NewSubscriber([]string{BrokerAddr}, cID)
		if err != nil {
			return fmt.Errorf("creating Kafka subscriber: %w", err)
		}

		// run for max. timeoutInSeconds seconds
		ctx, cancel := context.WithDeadline(ctx, time.Now().Add(consumerTimeout*time.Second))
		defer cancel()
		return runConsumer(ctx, sub)
	}

	pub, err := kafka.NewPublisher([]string{BrokerAddr})
	if err != nil {
		return fmt.Errorf("creating Kafka publisher: %w", err)
	}
	return runProducer(ctx, pub)
}

func runProducer(ctx context.Context, pub pubsub.Publisher) error {
	// automatically call and log Close on shutdown
	defer closePublisher(ctx, pub)

	data := []model.RatingEvent{
		{
			ProviderID: ProviderID,
			Version:    EventVersion,
			EventType:  model.RatingEventTypePut,
			RecordType: RecordTypeMovie,
			RecordID:   "the-matrix",
			UserID:     "1",
			Value:      8,
		},
		{
			ProviderID: ProviderID,
			Version:    EventVersion,
			EventType:  model.RatingEventTypePut,
			RecordType: RecordTypeMovie,
			RecordID:   "star-wars-001",
			UserID:     "2",
			Value:      9,
		},
		{
			ProviderID: ProviderID,
			Version:    EventVersion,
			EventType:  model.RatingEventTypeDel,
			RecordType: RecordTypeMovie,
			RecordID:   "star-wars-002",
			UserID:     "2",
		},
	}

	var count uint32
	for _, d := range data {
		// create a message
		msg := pubsub.Message{Topic: Topic}
		payload, err := json.Marshal(d)
		if err != nil {
			return fmt.Errorf("marshalling: %w", err)
		}
		msg.Value = payload

		// publish
		if err := pub.Publish(ctx, &msg); err != nil {
			return fmt.Errorf("publish: %w", err)
		}
		count++
	}

	// flush
	if err := pub.Flush(ctx); err != nil {
		return fmt.Errorf("flush: %w", err)
	}

	if count > 0 {
		log.Printf("succesfully produced %d events\n", count)
	}

	return nil
}

func runConsumer(ctx context.Context, sub pubsub.Subscriber) error {
	// automatically call and log Close on shutdown
	defer closeSubscriber(ctx, sub)

	// subscribe to a topic
	if err := sub.Subscribe(Topic); err != nil {
		panic(err)
	}

	// batch process messages before each commit
	msgCount := 0
	for {
		// consume
		msg, err := sub.Fetch(ctx)
		if err != nil {
			// exit cleanly - if error is due to cancelled context (meaning, shutdown is requested)
			if ctx.Err() != nil {
				log.Printf("stopping consumer: %v", context.Cause(ctx))
				return nil
			}
			return fmt.Errorf("fetch: %w", err)
		}
		if msg == nil {
			continue // continue if no message was received
		}

		// process
		fmt.Println(string(msg.Value))
		msgCount++

		// commit once a batch is done
		if msgCount == consumerBatchSize {
			msgCount = 0 // reset the count for next batch
			if err := sub.Commit(ctx); err != nil {
				return fmt.Errorf("marking batch for commit: %w", err)
			}
		}
	}
}

// closePublisher closes the Kafka publisher and logs any errors.
func closePublisher(ctx context.Context, pub pubsub.Publisher) {
	log.Printf("shutting down Kafka publisher")
	if err := pub.Close(ctx); err != nil {
		log.Println(err)
	}
}

// closeSubscriber closes the Kafka subscriber and logs any errors.
func closeSubscriber(ctx context.Context, sub pubsub.Subscriber) {
	// mark any remaining messages that were fetched but not committed
	// (e.g  receiving shutdown signal before an entire batch was fetched)
	sub.Commit(ctx)

	log.Printf("shutting down Kafka subscriber")
	if err := sub.Close(ctx); err != nil {
		log.Println(err)
	}
}
