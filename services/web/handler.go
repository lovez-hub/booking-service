// Package web serves the room booking interface and its API routes.
package web

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

//go:embed public
var assets embed.FS

func upstream(target *url.URL) http.HandlerFunc {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(req *httputil.ProxyRequest) {
			req.SetURL(target)
		},
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
		defer cancel()
		proxy.ServeHTTP(w, r.WithContext(ctx))
	}
}

// Handler serves the embedded site and the public routes of booking and analytics.
func Handler(booking, analytics *url.URL) http.Handler {
	public, err := fs.Sub(assets, "public")
	if err != nil {
		panic(err)
	}
	bookingProxy := upstream(booking)
	bookingAPI := http.StripPrefix("/api", bookingProxy)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_info", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /api/register", registerUser(bookingAPI.ServeHTTP))
	mux.Handle("GET /api/analytics/rooms/daily", http.StripPrefix("/api", upstream(analytics)))
	mux.Handle("GET /slots/{slotId}/book", bookingProxy)
	mux.Handle("POST /slots/{slotId}/book", bookingProxy)
	for _, route := range []string{
		"GET /api/_info",
		"POST /api/login",
		"GET /api/rooms/list",
		"GET /api/rooms/search",
		"GET /api/rooms/alternatives",
		"POST /api/rooms/create",
		"GET /api/rooms/{roomId}/schedule",
		"PUT /api/rooms/{roomId}/schedule",
		"POST /api/rooms/{roomId}/schedule/create",
		"GET /api/rooms/{roomId}/slots/list",
		"GET /api/rooms/{roomId}/closures",
		"POST /api/rooms/{roomId}/closures",
		"GET /api/rooms/{roomId}/closures/{closureId}/bookings",
		"DELETE /api/rooms/{roomId}/closures/{closureId}",
		"GET /api/bookings/my",
		"GET /api/bookings/my/calendar.ics",
		"GET /api/bookings/list",
		"POST /api/bookings/create",
		"POST /api/bookings/{bookingId}/cancel",
		"GET /api/bookings/{bookingId}/cancel-following",
		"POST /api/bookings/{bookingId}/cancel-following",
		"POST /api/bookings/{bookingId}/check-in",
		"POST /api/bookings/{bookingId}/reschedule",
		"POST /api/booking-series/preview",
		"POST /api/booking-series/confirm",
		"GET /api/subscriptions",
		"POST /api/subscriptions",
		"DELETE /api/subscriptions/{subscriptionId}",
		"GET /api/notifications",
	} {
		mux.Handle(route, bookingAPI)
	}
	mux.HandleFunc("GET /api/", http.NotFound)
	mux.Handle("GET /", http.FileServerFS(public))
	return mux
}
