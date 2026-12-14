package httpapi_test

import (
	"context"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/transport/http"
	"room-booking/services/booking/internal/usecase"
)

type registrationRecorder struct {
	httpapi.AccountService
	roles []string
}

func (s *registrationRecorder) Register(_ context.Context, email, _, role string) (domain.User, error) {
	s.roles = append(s.roles, role)
	return domain.User{Email: email, Role: role}, nil
}

func TestRestrictedRegistration(t *testing.T) {
	accounts := &registrationRecorder{}
	h := httpapi.New(nil, nil, accounts, nil, nil, httpapi.AuthConfig{SigningKey: testKey(t)})
	status(t, request(h, "POST", "/dummyLogin", "", `{"role":"admin"}`), 404)
	status(t, request(h, "POST", "/register", "", `{"role":"admin"}`), 403)
	status(t, request(h, "POST", "/register", "", `{"role":"user","Role":"admin"}`), 403)
	status(t, request(h, "POST", "/register", "", `{"role":"user","email":"a@example.test","password":"testing"}`), 201)
	if len(accounts.roles) != 1 || accounts.roles[0] != "user" {
		t.Fatalf("registration calls: %v", accounts.roles)
	}
}

func TestTokenVerification(t *testing.T) {
	key, otherKey := testKey(t), testKey(t)
	legacy := []byte("old-key-used-only-for-this-test")
	stub := &storeStub{}
	rooms, bookings := usecase.NewRooms(stub), usecase.NewBookings(stub)
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Hour).Unix()
	for _, tt := range []struct {
		name       string
		method     jwt.SigningMethod
		key        any
		legacy     []byte
		user, role string
		expires    int64
		status     int
	}{
		{"rsa token", jwt.SigningMethodRS256, key, nil, domain.UserID, "user", future, 200},
		{"different rsa key", jwt.SigningMethodRS256, otherKey, nil, domain.UserID, "user", future, 401},
		{"different rsa algorithm", jwt.SigningMethodRS384, key, nil, domain.UserID, "user", future, 401},
		{"expired", jwt.SigningMethodRS256, key, nil, domain.UserID, "user", past, 401},
		{"missing expiry", jwt.SigningMethodRS256, key, nil, domain.UserID, "user", 0, 401},
		{"invalid role", jwt.SigningMethodRS256, key, nil, domain.UserID, "external", future, 401},
		{"invalid identity", jwt.SigningMethodRS256, key, nil, "abc", "user", future, 401},
		{"legacy token", jwt.SigningMethodHS256, legacy, legacy, domain.UserID, "user", future, 200},
		{"legacy disabled", jwt.SigningMethodHS256, legacy, nil, domain.UserID, "user", future, 401},
		{"legacy wrong secret", jwt.SigningMethodHS256, []byte("incorrect"), legacy, domain.UserID, "user", future, 401},
		{"legacy expired", jwt.SigningMethodHS256, legacy, legacy, domain.UserID, "user", past, 401},
		{"legacy wrong algorithm", jwt.SigningMethodHS512, legacy, legacy, domain.UserID, "user", future, 401},
	} {
		t.Run(tt.name, func(t *testing.T) {
			claims := jwt.MapClaims{"user_id": tt.user, "role": tt.role}
			if tt.expires != 0 {
				claims["exp"] = tt.expires
			}
			raw, err := jwt.NewWithClaims(tt.method, claims).SignedString(tt.key)
			if err != nil {
				t.Fatal(err)
			}
			auth := httpapi.AuthConfig{SigningKey: key, LegacySecret: tt.legacy}
			handler := httpapi.New(rooms, bookings, nil, nil, nil, auth)
			w := request(handler, "GET", "/rooms/list", raw, "")
			status(t, w, tt.status)
			if tt.status == 401 && w.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatal("missing bearer challenge")
			}
		})
	}
}
