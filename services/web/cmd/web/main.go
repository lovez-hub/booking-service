// Command web serves the browser interface for room booking.
package main

import (
	"log"
	"net/http"
	"net/url"
	"os"
	"time"

	"room-booking/services/web"
)

func upstreamURL(name, fallback string) *url.URL {
	value := os.Getenv(name)
	if value == "" {
		value = fallback
	}
	target, err := url.Parse(value)
	if err != nil || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") {
		log.Fatalf("%s must be an absolute HTTP or HTTPS URL", name)
	}
	return target
}

func main() {
	address := os.Getenv("HTTP_ADDR")
	if address == "" {
		address = "127.0.0.1:8083"
	}
	booking := upstreamURL("BOOKING_URL", "http://127.0.0.1:8080")
	analytics := upstreamURL("ANALYTICS_URL", "http://127.0.0.1:8081")
	server := &http.Server{
		Addr:              address,
		Handler:           web.Handler(booking, analytics),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      25 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("serving room booking web at %s", address)
	log.Fatal(server.ListenAndServe())
}
