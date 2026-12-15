package model

type RatingEventType string

const (
	RatingEventTypePut = RatingEventType("put")
	RatingEventTypeDel = RatingEventType("delete")
)

// RatingEvent is an event model for ratings
type RatingEvent struct {
	// event metadata
	Version    int             `json:"version"`
	ProviderID string          `json:"providerID,omitempty"`
	EventType  RatingEventType `json:"eventType"`

	// rating data
	RecordType string `json:"recordType"`
	RecordID   string `json:"recordID"`
	UserID     string `json:"userID"`
	Value      uint8  `json:"value"`
}
