package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"room-booking/internal/identity"
	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/usecase"
)

type AccountService interface {
	Register(ctx context.Context, email, password, role string) (domain.User, error)
	Login(ctx context.Context, email, password string) (domain.Identity, error)
}

func (s *server) register(w http.ResponseWriter, r *http.Request) {
	var body struct{ Email, Password, Role string }
	if !decode(w, r, &body) {
		return
	}
	if !s.demoAuth && body.Role == identity.RoleAdmin {
		serviceError(w, domain.ErrForbidden)
		return
	}
	user, err := s.accounts.Register(r.Context(), body.Email, body.Password, body.Role)
	if err != nil {
		serviceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": map[string]any{
		"id": user.ID, "email": user.Email, "role": user.Role, "createdAt": user.CreatedAt.UTC(),
	}})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var body struct{ Email, Password string }
	if !decode(w, r, &body) {
		return
	}
	caller, err := s.accounts.Login(r.Context(), body.Email, body.Password)
	if err != nil {
		serviceError(w, err)
		return
	}
	s.issueToken(w, caller)
}

func (s *server) dummyLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Role string `json:"role"`
	}
	if !decode(w, r, &body) {
		return
	}
	caller, err := usecase.DummyIdentity(body.Role)
	if err != nil {
		serviceError(w, err)
		return
	}
	s.issueToken(w, caller)
}

func (s *server) issueToken(w http.ResponseWriter, caller domain.Identity) {
	now := time.Now()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, identity.Claims{
		UserID: caller.UserID, Role: caller.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(24 * time.Hour)),
		},
	})
	raw, err := token.SignedString(s.signingKey)
	if err != nil {
		writeError(w, 500, "INTERNAL_ERROR", "could not issue token")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]string{"token": raw})
}
