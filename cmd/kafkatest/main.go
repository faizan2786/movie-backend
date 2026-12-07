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
	Topic           = "ratings"
	ProducerID      = "test-producer"
	ConsumerID      = "test-consumer"
	EventVersion    = 1
	RecordTypeMovie = "movies"
)

func main() {

	var consume bool
	flag.BoolVar(&consume, "consume", false, "use for consuming messages from Kafka instead of producing")
	flag.BoolVar(&consume, "C", false, "use for consuming messages from Kafka instead of producing")
	flag.Parse()

	cID := ConsumerID // + "-" + uuid.New().String() // generate a unique consumer ID
	k, err := kafka.New([]string{"localhost"}, cID)
	if err != nil {
		panic(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop)

	if !consume {
		// prduce for 3 seconds
		ctx, cancel := context.WithDeadline(ctx, time.Now().Add(3*time.Second))
		defer cancel()
		runProducer(ctx, k)
	} else {
		runConsumer(ctx, k)
	}
}

func runProducer(ctx context.Context, broker pubsub.Broker) {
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
			panic(err)
		}
		msg.Value = payload

		// publish
		if err := broker.Publish(ctx, msg); err != nil {
			panic(err)
		}
		count++
	}

	// flush
	if err := broker.Flush(ctx); err != nil {
		panic(err)
	}

	if count > 0 {
		log.Printf("succesfully produced %d events\n", count)
	}
}

func runConsumer(ctx context.Context, broker pubsub.Broker) {
	// automatically call and log Close on shutdown
	defer close(ctx, broker)

	// subscribe to a topic
	if err := broker.Subscribe(Topic); err != nil {
		panic(err)
	}

	for {
		// consume
		msg, err := broker.Fetch(ctx)
		if err != nil {
			// exit cleanly - if error is due to cancelled context (meaning, shutdown is requested)
			if ctx.Err() != nil {
				return
			}
			panic(err)
		}
		if msg == nil {
			continue // continue if no message was received
		}

		// process
		fmt.Println(string(msg.Value))

		// commit
		if err := broker.Commit(ctx); err != nil {
			// exit cleanly - if error is due to cancelled context (meaning, shutdown is requested)
			if ctx.Err() != nil {
				return
			}
			panic(err)
		}
	}
}

// close Kafka and log any errors.
func close(ctx context.Context, kafka pubsub.Broker) {
	log.Printf("shutting down Kafka operations")
	if err := kafka.Close(ctx); err != nil {
		log.Println(err)
	}
}
