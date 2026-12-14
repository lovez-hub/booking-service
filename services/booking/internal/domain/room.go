package domain

import (
	"fmt"
	"strings"
	"time"
)

type RoomInput struct {
	Name        string
	Description *string
	Capacity    *int
	Building    *string
	Equipment   []string
}

type Room struct {
	RoomInput
	ID        string
	CreatedAt time.Time
}

type RoomMatch struct {
	Room Room
	Slot Slot
}

func (input RoomInput) Normalized() (RoomInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || (input.Capacity != nil && *input.Capacity < 0) {
		return RoomInput{}, fmt.Errorf("%w: name must be nonempty and capacity cannot be negative", ErrInvalidRequest)
	}
	if strings.ContainsRune(input.Name, '\x00') || (input.Description != nil && strings.ContainsRune(*input.Description, '\x00')) {
		return RoomInput{}, fmt.Errorf("%w: room text cannot contain a null character", ErrInvalidRequest)
	}
	var err error
	input.Building, input.Equipment, err = normalizeRoomAttributes(input.Building, input.Equipment)
	return input, err
}
