package analytics

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"room-booking/internal/identity"
)

type reportFunc func(context.Context, time.Time) ([]RoomDaily, error)

func (f reportFunc) Daily(ctx context.Context, d time.Time) ([]RoomDaily, error) { return f(ctx, d) }

func TestDailyReport(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	token := func(role string) string {
		t.Helper()
		claims := identity.Claims{UserID: "00000000-0000-4000-8000-000000000001", Role: role, RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}}
		s, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	admin, user := token(identity.RoleAdmin), token(identity.RoleUser)
	for _, tt := range []struct {
		name, path, token string
		fail              bool
		status            int
	}{
		{"health", "/_info", "", false, 200},
		{"unauthenticated", "/analytics/rooms/daily?date=2500-07-01", "", false, 401},
		{"user cannot read", "/analytics/rooms/daily?date=2500-07-01", user, false, 403},
		{"missing date", "/analytics/rooms/daily", admin, false, 400},
		{"invalid calendar date", "/analytics/rooms/daily?date=2027-02-29", admin, false, 400},
		{"unavailable", "/analytics/rooms/daily?date=2500-07-01", admin, true, 503},
		{"report", "/analytics/rooms/daily?date=2500-07-01", admin, false, 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHandler(reportFunc(func(_ context.Context, d time.Time) ([]RoomDaily, error) {
				if d.Format(time.DateOnly) != "2500-07-01" || d.Location() != time.UTC {
					t.Fatalf("unexpected report date %v", d)
				}
				if tt.fail {
					return nil, errors.New("temporary database failure")
				}
				return nil, nil
			}), &key.PublicKey)
			r := httptest.NewRequest(http.MethodGet, tt.path, nil)
			if tt.token != "" {
				r.Header.Set("Authorization", "Bearer "+tt.token)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tt.status {
				t.Fatalf("got status %d, want %d", w.Code, tt.status)
			}
			if tt.name == "report" {
				var response struct {
					Date  string
					Rooms []RoomDaily
				}
				if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Rooms == nil || response.Date != "2500-07-01" {
					t.Fatalf("unexpected response %s", w.Body)
				}
			}
		})
	}
}
