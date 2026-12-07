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
	ProducerID = "test-producer"
	ConsumerID = "test-consumer"

	EventVersion    = 1
	RecordTypeMovie = "movies"

	BatchSize       = 4
	consumerTimeout = 10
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

	cID := ConsumerID // + "-" + uuid.New().String() // generate a unique consumer ID
	k, err := kafka.New([]string{BrokerAddr}, cID)
	if err != nil {
		return fmt.Errorf("creating Kafka client: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop)

	if consume {
		// run for max. timeoutInSeconds seconds
		ctx, cancel := context.WithDeadline(ctx, time.Now().Add(consumerTimeout*time.Second))
		defer cancel()
		return runConsumer(ctx, k)
	} else {
		return runProducer(ctx, k)
	}
}

func runProducer(ctx context.Context, broker pubsub.Broker) error {
	// automatically call and log Close on shutdown
	defer close(ctx, broker)

	data := []model.RatingEvent{
		{
			ProducerID: ProducerID,
			Version:    EventVersion,
			RecordType: RecordTypeMovie,
			RecordID:   "the-matrix",
			UserID:     "1",
			Value:      8,
		},
		{
			ProducerID: ProducerID,
			Version:    EventVersion,
			RecordType: RecordTypeMovie,
			RecordID:   "star-wars-001",
			UserID:     "2",
			Value:      9,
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
		if err := broker.Publish(ctx, msg); err != nil {
			return fmt.Errorf("publish: %w", err)
		}
		count++
	}

	// flush
	if err := broker.Flush(ctx); err != nil {
		return fmt.Errorf("flush: %w", err)
	}

	if count > 0 {
		log.Printf("succesfully produced %d events\n", count)
	}

	return nil
}

func runConsumer(ctx context.Context, broker pubsub.Broker) error {
	// automatically call and log Close on shutdown
	defer close(ctx, broker)

	// subscribe to a topic
	if err := broker.Subscribe(Topic); err != nil {
		panic(err)
	}

	// batch process messages before each commit
	msgCount := 0
	for {
		// consume
		msg, err := broker.Fetch(ctx)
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
		if msgCount == BatchSize {
			msgCount = 0 // reset the count for next batch
			if err := broker.Commit(ctx); err != nil {
				return fmt.Errorf("marking batch for commit: %w", err)
			}
		}
	}
}

// close Kafka and log any errors.
func close(ctx context.Context, broker pubsub.Broker) {
	// mark any remaining messages that were fetched but not committed
	// (e.g  recieiving shutdown signal before an entire batch was fetched)
	broker.Commit(ctx)

	log.Printf("shutting down Kafka operations")
	if err := broker.Close(ctx); err != nil {
		log.Println(err)
	}
}
