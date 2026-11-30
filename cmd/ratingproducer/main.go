package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/faizan2786/movie-backend/pkg/pubsub"
	"github.com/faizan2786/movie-backend/pkg/pubsub/kafka"
)

const Topic = "test"

func main() {
	data := []struct {
		FirstName string
		LastName  string
		Age       int
	}{
		{
			"Faizan", "Patel", 33,
		},
		{
			"John", "Doe", 55,
		},
	}

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(3*time.Second))
	defer cancel()

	k, err := kafka.New([]string{"localhost"}, "test-consumer")
	if err != nil {
		panic(err)
	}

	for _, d := range data {
		// create a message
		msg := pubsub.Message{Topic: Topic}
		payload, err := json.Marshal(d)
		if err != nil {
			panic(err)
		}
		msg.Value = payload

		// publish
		if err := k.Publish(ctx, msg); err != nil {
			panic(err)
		}
	}

	// flush
	if err := k.Flush(ctx); err != nil {
		panic(err)
	}

	// close
	if err := k.Close(ctx); err != nil {
		panic(err)
	}
}
