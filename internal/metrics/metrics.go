// Package metrics collects HTTP metrics in a registry owned by one API instance.
package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// NewHandler instruments api and exposes its Prometheus metrics at GET /metrics.
func NewHandler(api http.Handler, collectors ...prometheus.Collector) http.Handler {
	registry := prometheus.NewRegistry()
	requests := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "room_booking_http_requests_total",
		Help: "Number of completed API requests.",
	}, []string{"route", "status"})
	duration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "room_booking_http_request_duration_seconds",
		Help:    "Time spent serving API requests.",
		Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.2, 0.5, 1, 5},
	}, []string{"route"})
	registry.MustRegister(requests, duration)
	registry.MustRegister(collectors...)

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		result := &statusWriter{ResponseWriter: w}
		api.ServeHTTP(result, r)

		code := result.status
		if code == 0 {
			code = http.StatusOK
		}
		route := r.Pattern
		switch {
		case code >= 300 && code < 400:
			// ServeMux can place a client-supplied redirect path in Pattern.
			route = "redirect"
		case route == "":
			route = "unmatched"
		}
		requests.WithLabelValues(route, strconv.Itoa(code)).Inc()
		duration.WithLabelValues(route).Observe(time.Since(start).Seconds())
	})
	return mux
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}
