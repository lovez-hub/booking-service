package domain_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"room-booking/services/booking/internal/domain"
)

func TestRoomAttributeLimits(t *testing.T) {
	maxTags := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", strings.Repeat("ё", 24)}
	valid, err := (domain.RoomFilter{Building: new(strings.Repeat("Я", 64)), Equipment: maxTags}).Normalized()
	if err != nil || len(valid.Equipment) != 12 || *valid.Building != strings.Repeat("я", 64) {
		t.Fatalf("limit case: %+v, %v", valid, err)
	}
	for _, f := range []domain.RoomFilter{
		{Building: new("   ")}, {Building: new(strings.Repeat("Я", 65))},
		{Equipment: []string{strings.Repeat("ё", 25)}}, {Equipment: append(slices.Clone(maxTags), "too many")},
		{Building: new("a\x00b")}, {Equipment: []string{"a\nb"}}, {Equipment: []string{"\xff"}},
	} {
		if _, err := f.Normalized(); !errors.Is(err, domain.ErrInvalidRequest) {
			t.Fatalf("invalid criteria %+v: %v", f, err)
		}
	}
}
