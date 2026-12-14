package usecase_test

import (
	"errors"
	"strings"
	"testing"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/usecase"
)

func TestRegisterValidatesBeforeWriting(t *testing.T) {
	accounts := usecase.NewAccounts(nil)
	for _, tt := range []struct{ name, email, password, role string }{
		{"display name", "Alice <alice@example.test>", "password", "user"},
		{"missing password", "alice@example.test", "", "user"},
		{"bcrypt byte limit", "alice@example.test", strings.Repeat("ø", 37), "user"},
		{"missing role", "alice@example.test", "password", ""},
		{"unknown role", "alice@example.test", "password", "guest"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := accounts.Register(t.Context(), tt.email, tt.password, tt.role)
			if !errors.Is(err, domain.ErrInvalidRequest) {
				t.Fatalf("expected invalid request, got %v", err)
			}
		})
	}
}
