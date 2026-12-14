package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"room-booking/services/booking/internal/domain"
)

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("write JSON response", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func invalid(w http.ResponseWriter, message string) {
	writeError(w, http.StatusBadRequest, "INVALID_REQUEST", message)
}

func serviceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrRoomClosed):
		writeError(w, 409, "ROOM_CLOSED", err.Error())
	case errors.Is(err, domain.ErrClosureNotFound):
		writeError(w, 404, "CLOSURE_NOT_FOUND", err.Error())
	case errors.Is(err, domain.ErrClosureConflict):
		writeError(w, 409, "CLOSURE_CONFLICT", err.Error())
	case errors.Is(err, domain.ErrCheckInUnavailable):
		writeError(w, 409, "CHECK_IN_UNAVAILABLE", err.Error())
	case errors.Is(err, domain.ErrRoomNotFound):
		writeError(w, 404, "ROOM_NOT_FOUND", "room not found")
	case errors.Is(err, domain.ErrSlotNotFound):
		writeError(w, 404, "SLOT_NOT_FOUND", "slot not found")
	case errors.Is(err, domain.ErrBookingNotFound):
		writeError(w, 404, "BOOKING_NOT_FOUND", "booking not found")
	case errors.Is(err, domain.ErrSeriesChanged):
		writeError(w, 409, "SERIES_CHANGED", err.Error())
	case errors.Is(err, domain.ErrBookingChanged):
		writeError(w, 409, "BOOKING_CHANGED", "booking no longer occupies the expected slot")
	case errors.Is(err, domain.ErrBookingInactive):
		writeError(w, 409, "BOOKING_INACTIVE", "booking is not active")
	case errors.Is(err, domain.ErrScheduleExists):
		writeError(w, 409, "SCHEDULE_EXISTS", "schedule already exists")
	case errors.Is(err, domain.ErrScheduleNotFound):
		writeError(w, 404, "SCHEDULE_NOT_FOUND", "schedule not found")
	case errors.Is(err, domain.ErrScheduleConflict):
		writeError(w, 409, "SCHEDULE_CONFLICT", "the schedule would exclude an active booking")
	case errors.Is(err, domain.ErrSlotBooked):
		writeError(w, 409, "SLOT_ALREADY_BOOKED", "slot is already booked")
	case errors.Is(err, domain.ErrIdempotencyConflict):
		writeError(w, 409, "IDEMPOTENCY_CONFLICT", "this key was used with different booking parameters")
	case errors.Is(err, domain.ErrInvalidCredentials):
		writeError(w, 401, "UNAUTHORIZED", "invalid email or password")
	case errors.Is(err, domain.ErrForbidden):
		writeError(w, 403, "FORBIDDEN", "access forbidden")
	case errors.Is(err, domain.ErrInvalidRequest):
		invalid(w, err.Error())
	case errors.Is(err, domain.ErrPastSlot):
		invalid(w, "slot has already started")
	default:
		slog.Error("booking operation failed", "error", err)
		writeError(w, 500, "INTERNAL_ERROR", "internal server error")
	}
}

func respond(w http.ResponseWriter, status int, field string, value any, err error) {
	if err != nil {
		serviceError(w, err)
		return
	}
	writeJSON(w, status, map[string]any{field: value})
}

func mapList[T, U any](items []T, convert func(T) U) []U {
	result := make([]U, len(items))
	for i, item := range items {
		result[i] = convert(item)
	}
	return result
}

func decode(w http.ResponseWriter, r *http.Request, dest any) bool {
	const maxBodyBytes = 1 << 20
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err := decoder.Decode(dest); err != nil {
		invalid(w, "expected a JSON object")
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		invalid(w, "expected exactly one JSON object")
		return false
	}
	return true
}

func canonicalID(raw string) (string, bool) {
	if len(raw) != 36 {
		return "", false
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return "", false
	}
	return id.String(), true
}

func pathID(w http.ResponseWriter, r *http.Request, key string) (string, bool) {
	id, ok := canonicalID(r.PathValue(key))
	if !ok {
		invalid(w, key+" must be a UUID")
	}
	return id, ok
}
