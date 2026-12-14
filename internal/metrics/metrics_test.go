package metrics_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"room-booking/internal/metrics"
)

func TestMetricsRouteLabelsAndIsolation(t *testing.T) {
	api := http.NewServeMux()
	api.HandleFunc("GET /rooms/{roomId}/slots/list", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	api.HandleFunc("POST /bookings/create", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
	})
	handler := metrics.NewHandler(api)
	for _, path := range []string{"/rooms/room-one/slots/list", "/rooms/room-two/slots/list", "/unknown-resource"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/bookings/create", nil))

	scrape := func(h http.Handler) string {
		t.Helper()
		response := httptest.NewRecorder()
		h.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if response.Code != http.StatusOK {
			t.Fatalf("scrape returned HTTP %d", response.Code)
		}
		return response.Body.String()
	}
	result := scrape(handler)
	for _, want := range []string{
		`room_booking_http_requests_total{route="GET /rooms/{roomId}/slots/list",status="200"} 2`,
		`room_booking_http_requests_total{route="POST /bookings/create",status="409"} 1`,
		`room_booking_http_requests_total{route="unmatched",status="404"} 1`,
		`room_booking_http_request_duration_seconds_count{route="GET /rooms/{roomId}/slots/list"} 2`,
	} {
		if !strings.Contains(result, want) {
			t.Errorf("missing metric %q", want)
		}
	}
	if strings.Contains(result, "room-one") || strings.Contains(result, "unknown-resource") {
		t.Error("observed a raw URL in metrics")
	}
	if strings.Contains(scrape(metrics.NewHandler(api)), "room_booking_http_requests_total{") {
		t.Error("new API instance inherited another registry's requests")
	}
}
