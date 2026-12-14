package analytics

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"room-booking/internal/identity"
	"room-booking/internal/metrics"
)

type reporter interface {
	Daily(context.Context, time.Time) ([]RoomDaily, error)
}

func NewHandler(store reporter, key *rsa.PublicKey, collectors ...prometheus.Collector) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_info", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	auth := identity.NewAuthorization(key, nil, writeError)
	mux.HandleFunc("GET /analytics/rooms/daily", auth.Require(identity.RoleAdmin, func(w http.ResponseWriter, r *http.Request, _ string) {
		raw := r.URL.Query().Get("date")
		day, err := time.Parse(time.DateOnly, raw)
		if err != nil || day.Year() < 1 {
			writeError(w, 400, "INVALID_REQUEST", "date must be a calendar date in YYYY-MM-DD format")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		rooms, err := store.Daily(ctx, day)
		if err != nil {
			slog.Error("query daily room report", "error", err)
			writeError(w, 503, "REPORT_UNAVAILABLE", "report temporarily unavailable")
			return
		}
		if rooms == nil {
			rooms = []RoomDaily{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Date  string      `json:"date"`
			Rooms []RoomDaily `json:"rooms"`
		}{raw, rooms})
	}))
	return metrics.NewHandler(mux, collectors...)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}
