package main

import (
	"context"
	_ "embed"
	"encoding/json/v2"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/faizan2786/movie-backend/pkg/model"
	"github.com/faizan2786/movie-backend/pkg/pubsub"
	"github.com/faizan2786/movie-backend/pkg/pubsub/kafka"
)

const (
	BrokerAddr = "127.0.0.1" // "localhost"
	Topic      = "ratings"
)

//go:embed events.json
var fileContent []byte

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var filePath string
	flag.StringVar(&filePath, "filepath", "",
		"Path to the file containing array of rating records in json format. If not provided, embedded records will be used instead.")
	flag.Parse()

	data := fileContent

	// read the input file (if specified)
	if filePath != "" {
		var err error
		if data, err = os.ReadFile(filePath); err != nil {
			return fmt.Errorf("reading file %q: %w", filePath, err)
		}
	}

	// create kafka publisher & close it on exit
	pub, err := kafka.NewPublisher([]string{BrokerAddr})
	if err != nil {
		return fmt.Errorf("creating kafka producer client: %w", err)
	}
	defer func() {
		log.Printf("closing kafka producer")
		if err := pub.Close(context.Background()); err != nil {
			log.Println(err)
		}
	}()

	// run the producer
	return runProducer(context.Background(), pub, data)
}

func runProducer(ctx context.Context, pub pubsub.Publisher, fileEvents []byte) error {
	events, err := parseRatingEvents(fileEvents)
	if err != nil {
		return fmt.Errorf("parsing events: %w", err)
	}

	for _, e := range events {
		// create a message
		msg, err := msgFromEvent(e)
		if err != nil {
			return err
		}
		// publish
		if err := pub.Publish(ctx, msg); err != nil {
			return fmt.Errorf("publish: %w", err)
		}
	}

	// flush
	if err := pub.Flush(ctx); err != nil {
		return fmt.Errorf("flush: %w", err)
	}

	if len(events) > 0 {
		log.Printf("successfully produced %d rating events\n", len(events))
	} else {
		log.Println("no events to produce")
	}

	return nil
}

func parseRatingEvents(data []byte) ([]*model.RatingEvent, error) {
	var events []*model.RatingEvent
	if err := json.Unmarshal(data, &events); err != nil {
		return nil, err
	}
	return events, nil
}

// msgFromEvent returns a pubsub Message from a rating event.
func msgFromEvent(e *model.RatingEvent) (*pubsub.Message, error) {
	msg := pubsub.Message{Topic: Topic}

	// set partition key
	msg.Key = []byte(msgKey(e))

	// set the value
	payload, err := json.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("marshal event: %w", err)
	}
	msg.Value = payload

	return &msg, nil
}

// msgKey returns a partition key for a given rating event.
func msgKey(e *model.RatingEvent) string {
	return fmt.Sprintf("%s:%s", e.RecordID, e.UserID)
}
