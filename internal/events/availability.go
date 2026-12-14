package events

import (
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
)

const DefaultAvailabilityTopic = "room-booking.availability-matched.v1"

// AvailabilityMatched is addressed to the mail service on its dedicated topic.
// The subscription ID identifies one logical notification across Kafka replays.
type AvailabilityMatched struct {
	SchemaVersion  int       `json:"schemaVersion"`
	EventID        string    `json:"eventId"`
	SubscriptionID string    `json:"subscriptionId"`
	RecipientEmail string    `json:"recipientEmail"`
	RoomID         string    `json:"roomId"`
	RoomName       string    `json:"roomName"`
	SlotID         string    `json:"slotId"`
	SlotStart      time.Time `json:"slotStart"`
}

func DecodeAvailability(raw []byte) (AvailabilityMatched, error) {
	var event AvailabilityMatched
	if err := json.Unmarshal(raw, &event); err != nil {
		return AvailabilityMatched{}, errors.New("invalid availability event JSON")
	}
	if event.SchemaVersion != 1 {
		return AvailabilityMatched{}, errors.New("unsupported availability event version")
	}
	if !validMailIDs(event.EventID, event.SubscriptionID, event.RoomID, event.SlotID) {
		return AvailabilityMatched{}, errors.New("invalid availability event identifier")
	}
	if !validRecipient(event.RecipientEmail) {
		return AvailabilityMatched{}, errors.New("invalid availability recipient")
	}
	event.SlotStart = event.SlotStart.UTC()
	if !validMailTime(event.SlotStart) || !validMailText(event.RoomName) {
		return AvailabilityMatched{}, errors.New("invalid availability slot details")
	}
	return event, nil
}

func validMailIDs(ids ...string) bool {
	for _, id := range ids {
		if len(id) != 36 || uuid.Validate(id) != nil {
			return false
		}
	}
	return true
}

func validRecipient(value string) bool {
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value && !strings.ContainsAny(value, "\r\n")
}

func validMailTime(instant time.Time) bool {
	return !instant.IsZero() && instant.Year() >= 1 && instant.Year() <= 9999
}
