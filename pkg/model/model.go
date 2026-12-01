package model

// RatingEvent is an event model for ratings
type RatingEvent struct {
	// event metadata
	Version    int    `json:"version"`
	ProducerID string `json:"producerID,omitempty"`

	// rating data
	RecordType string `json:"recordType"`
	RecordID   string `json:"recordID"`
	UserID     string `json:"userID"`
	Value      uint8  `json:"value"`
}
