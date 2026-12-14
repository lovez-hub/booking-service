package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"room-booking/internal/identity"
)

type registration struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

// Self-service registration always sends a freshly encoded employee account to booking.
func registerUser(forward http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		decoder.DisallowUnknownFields()
		var input *registration
		if err := decoder.Decode(&input); err != nil || input == nil || decoder.Decode(new(any)) != io.EOF {
			registrationError(w, http.StatusBadRequest, "INVALID_REQUEST", "expected a registration object")
			return
		}
		if input.Role != "" && input.Role != identity.RoleUser {
			registrationError(w, http.StatusForbidden, "FORBIDDEN", "only user accounts can be registered here")
			return
		}
		input.Role = identity.RoleUser
		body, err := json.Marshal(input)
		if err != nil {
			registrationError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not encode registration")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		r.TransferEncoding = nil
		r.Trailer = nil
		r.Header.Set("Content-Type", "application/json")
		forward(w, r)
	}
}

func registrationError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}
