package ingester

import (
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/faizan2786/movie-backend/pkg/model"
	"github.com/faizan2786/movie-backend/pkg/pubsub"
)

// RatingEventFromMsg returns a [model.RatingEvent] from a [pubsub.Message].
//
// It returns an error if the message is nil or the payload unmarshalling fails.
func RatingEventFromMsg(msg *pubsub.Message) (model.RatingEvent, error) {
	if msg == nil {
		return model.RatingEvent{}, errors.New("cannot convert a nil msg")
	}

	var e model.RatingEvent
	if err := json.Unmarshal(msg.Value, &e); err != nil {
		return model.RatingEvent{}, fmt.Errorf("unmarshalling message into a RatingEvent: %w", err)
	}
	return e, nil
}
