package domain

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RoomFilter requires every specified criterion, including every equipment tag.
type RoomFilter struct {
	MinCapacity *int     `json:"minCapacity,omitempty"`
	Building    *string  `json:"building,omitempty"`
	Equipment   []string `json:"equipment,omitempty"`
}

func (f RoomFilter) Empty() bool {
	return f.MinCapacity == nil && f.Building == nil && len(f.Equipment) == 0
}

func (f RoomFilter) Normalized() (RoomFilter, error) {
	if f.MinCapacity != nil && *f.MinCapacity < 1 {
		return RoomFilter{}, fmt.Errorf("%w: minCapacity must be positive", ErrInvalidRequest)
	}
	building, equipment, err := normalizeRoomAttributes(f.Building, f.Equipment)
	if err != nil {
		return RoomFilter{}, err
	}
	f.Building = BuildingKey(building)
	f.Equipment = equipment
	return f, nil
}

func BuildingKey(name *string) *string {
	if name == nil {
		return nil
	}
	key := strings.ToLower(*name)
	return &key
}

func normalizeRoomAttributes(building *string, equipment []string) (*string, []string, error) {
	if building != nil {
		name := strings.TrimSpace(*building)
		if !validLabel(name, 128) || len(strings.ToLower(name)) > 128 {
			return nil, nil, fmt.Errorf("%w: building must contain 1 to 128 bytes of text", ErrInvalidRequest)
		}
		building = &name
	}
	if len(equipment) > 12 {
		return nil, nil, fmt.Errorf("%w: provide at most 12 equipment tags", ErrInvalidRequest)
	}
	tags := make([]string, 0, len(equipment))
	for _, raw := range equipment {
		raw = strings.TrimSpace(raw)
		tag := strings.ToLower(raw)
		if !validLabel(raw, 48) || len(tag) > 48 {
			return nil, nil, fmt.Errorf("%w: equipment tags must contain 1 to 48 bytes of text", ErrInvalidRequest)
		}
		tags = append(tags, tag)
	}
	slices.Sort(tags)
	return building, slices.Compact(tags), nil
}

func validLabel(s string, maxBytes int) bool {
	return s != "" && len(s) <= maxBytes && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}
