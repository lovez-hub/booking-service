package domain_test

import (
	"errors"
	"slices"
	"testing"

	"room-booking/services/booking/internal/domain"
)

func TestRoomInput(t *testing.T) {
	negative, zero := -1, 0
	description := "desk\x00"
	cases := []struct {
		name  string
		input domain.RoomInput
		valid bool
	}{
		{"trim surrounding whitespace", domain.RoomInput{Name: "  Atlas  "}, true},
		{"zero capacity", domain.RoomInput{Name: "Atlas", Capacity: &zero}, true},
		{"empty name", domain.RoomInput{Name: " "}, false},
		{"negative capacity", domain.RoomInput{Name: "Atlas", Capacity: &negative}, false},
		{"null in name", domain.RoomInput{Name: "Atlas\x00"}, false},
		{"null in description", domain.RoomInput{Name: "Atlas", Description: &description}, false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.input.Normalized()
			if tt.valid {
				if err != nil || got.Name != "Atlas" || got.Capacity != tt.input.Capacity {
					t.Fatalf("normalized room = %+v, %v", got, err)
				}
			} else if !errors.Is(err, domain.ErrInvalidRequest) {
				t.Fatalf("error = %v, want invalid request", err)
			}
		})
	}
}

func TestScheduleForCreation(t *testing.T) {
	original := domain.Schedule{
		ID: "client-id", RoomID: "room-id", DaysOfWeek: []int{7, 1, 1}, StartTime: "8:05", EndTime: "11:05",
	}
	got, err := original.ForCreation()
	if err != nil || got.ID != "" || got.RoomID != original.RoomID || got.StartTime != "08:05" || got.EndTime != "11:05" || !slices.Equal(got.DaysOfWeek, []int{1, 7}) {
		t.Fatalf("normalized schedule = %+v, %v", got, err)
	}
	if !slices.Equal(original.DaysOfWeek, []int{7, 1, 1}) {
		t.Fatalf("input weekdays changed: %v", original.DaysOfWeek)
	}
	original.DaysOfWeek = []int{}
	got, err = original.ForCreation()
	if err != nil || got.DaysOfWeek == nil || len(got.DaysOfWeek) != 0 {
		t.Fatalf("empty working week = %+v, %v", got, err)
	}
}

func TestInvalidSchedule(t *testing.T) {
	cases := []struct {
		name  string
		days  []int
		start string
		end   string
	}{
		{"missing weekdays", nil, "09:00", "12:00"},
		{"weekday below range", []int{0}, "09:00", "12:00"},
		{"weekday above range", []int{8}, "09:00", "12:00"},
		{"invalid start", []int{1}, "08:60", "12:00"},
		{"invalid end", []int{1}, "08:00", "24:00"},
		{"empty interval", []int{1}, "08:00", "08:00"},
		{"reversed interval", []int{1}, "18:00", "08:00"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			input := domain.Schedule{DaysOfWeek: tt.days, StartTime: tt.start, EndTime: tt.end}
			if _, err := input.ForCreation(); !errors.Is(err, domain.ErrInvalidRequest) {
				t.Fatalf("error = %v, want invalid request", err)
			}
		})
	}
}
