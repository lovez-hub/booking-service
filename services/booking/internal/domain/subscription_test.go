package domain

import (
	"errors"
	"testing"
	"time"
)

func TestValidateSubscription(t *testing.T) {
	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	start := now.Add(30 * time.Minute)
	for _, tc := range []struct {
		name        string
		start       time.Time
		minCapacity *int
		valid       bool
	}{
		{"no capacity limit", start, nil, true},
		{"positive minimum", start.In(time.FixedZone("MSK", 3*3600)), new(1), true},
		{"past slot", now.Add(-time.Hour), nil, false},
		{"started slot", now, nil, false},
		{"fraction of a minute", start.Add(time.Nanosecond), nil, false},
		{"past RFC3339 range", time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), nil, false},
		{"zero capacity", start, new(0), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSubscription(tc.start, tc.minCapacity, now)
			if tc.valid && err != nil || !tc.valid && !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("valid=%t err=%v", tc.valid, err)
			}
		})
	}
}
