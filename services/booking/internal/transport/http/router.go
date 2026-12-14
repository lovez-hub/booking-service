// Package httpapi serves the room booking HTTP API.
package httpapi

import (
	"context"
	"crypto/rsa"
	"net/http"
	"time"

	"room-booking/internal/identity"
	"room-booking/services/booking/internal/domain"
)

type RoomService interface {
	Alternatives(ctx context.Context, start, end time.Time, filter domain.RoomFilter, limit int) ([]domain.RoomMatch, error)
	CreateRoom(context.Context, domain.RoomInput) (domain.Room, error)
	Rooms(context.Context, domain.RoomFilter) ([]domain.Room, error)
	Search(context.Context, time.Time, domain.RoomFilter) ([]domain.RoomMatch, error)
	CreateSchedule(context.Context, domain.Schedule) (domain.Schedule, error)
	GetSchedule(context.Context, string) (domain.Schedule, error)
	UpdateSchedule(context.Context, domain.Schedule) (domain.Schedule, error)
	Slots(ctx context.Context, roomID string, date time.Time) ([]domain.Slot, error)
}

type BookingService interface {
	PreviewCancelFollowing(ctx context.Context, userID, bookingID string) ([]string, error)
	CancelFollowing(ctx context.Context, userID, bookingID string, expected []string) (int, error)
	Calendar(ctx context.Context, userID string) ([]domain.CalendarEntry, error)
	CheckIn(ctx context.Context, userID, bookingID string) (domain.Booking, error)
	PreviewSeries(context.Context, domain.WeeklySeries) ([]domain.SeriesOccurrence, error)
	ConfirmSeries(context.Context, string, string, domain.WeeklySeries, []time.Time) (domain.SeriesResult, error)
	Reschedule(ctx context.Context, userID, bookingID, fromSlotID, slotID string) (domain.Booking, error)
	CreateBooking(ctx context.Context, userID string, req domain.BookingRequest) (domain.Booking, error)
	CancelBooking(ctx context.Context, userID, bookingID string) (domain.Booking, error)
	MyBookings(ctx context.Context, userID string, includeOngoing bool) ([]domain.PersonalBookingDetails, error)
	Bookings(ctx context.Context, page, pageSize int) ([]domain.BookingDetails, int, error)
}

type server struct {
	closures   ClosureService
	waitlist   WaitlistService
	accounts   AccountService
	rooms      RoomService
	bookings   BookingService
	signingKey *rsa.PrivateKey
	demoAuth   bool
}

// AuthConfig controls token signing and explicit access to the demo endpoints.
type AuthConfig struct {
	SigningKey   *rsa.PrivateKey
	LegacySecret []byte
	Demo         bool
}

// New mounts the HTTP API and its JWT and role checks.
func New(
	rooms RoomService,
	bookings BookingService,
	accounts AccountService,
	waitlist WaitlistService,
	closures ClosureService,
	cfg AuthConfig,
) http.Handler {
	s := &server{
		closures: closures, rooms: rooms, bookings: bookings,
		accounts: accounts, waitlist: waitlist, signingKey: cfg.SigningKey, demoAuth: cfg.Demo,
	}
	auth := identity.NewAuthorization(&cfg.SigningKey.PublicKey, cfg.LegacySecret, writeError)
	mux := http.NewServeMux()
	s.mountWaitlist(mux, auth)
	s.mountClosures(mux, auth)
	mux.HandleFunc("GET /slots/{slotId}/book", s.mailBooking)
	mux.HandleFunc("POST /slots/{slotId}/book", s.mailBooking)
	mux.HandleFunc("POST /booking-series/preview", auth.Require(identity.RoleUser, s.previewSeries))
	mux.HandleFunc("POST /booking-series/confirm", auth.Require(identity.RoleUser, s.confirmSeries))
	mux.HandleFunc("POST /bookings/{bookingId}/check-in", auth.Require(identity.RoleUser, s.checkIn))
	mux.HandleFunc("GET /_info", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	if cfg.Demo {
		mux.HandleFunc("POST /dummyLogin", s.dummyLogin)
	}
	mux.HandleFunc("POST /register", s.register)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /rooms/list", auth.Require("", s.listRooms))
	mux.HandleFunc("GET /rooms/search", auth.Require("", s.searchRooms))
	mux.HandleFunc("GET /rooms/alternatives", auth.Require("", s.roomAlternatives))
	mux.HandleFunc("POST /rooms/create", auth.Require(identity.RoleAdmin, s.createRoom))
	mux.HandleFunc("POST /rooms/{roomId}/schedule/create", auth.Require(identity.RoleAdmin, s.saveSchedule))
	mux.HandleFunc("GET /rooms/{roomId}/schedule", auth.Require(identity.RoleAdmin, s.getSchedule))
	mux.HandleFunc("PUT /rooms/{roomId}/schedule", auth.Require(identity.RoleAdmin, s.saveSchedule))
	mux.HandleFunc("GET /rooms/{roomId}/slots/list", auth.Require("", s.slots))
	mux.HandleFunc("POST /bookings/create", auth.Require(identity.RoleUser, s.createBooking))
	mux.HandleFunc("GET /bookings/{bookingId}/cancel-following", auth.Require(identity.RoleUser, s.previewCancelFollowing))
	mux.HandleFunc("POST /bookings/{bookingId}/cancel-following", auth.Require(identity.RoleUser, s.cancelFollowing))
	mux.HandleFunc("POST /bookings/{bookingId}/cancel", auth.Require(identity.RoleUser, s.cancelBooking))
	mux.HandleFunc("POST /bookings/{bookingId}/reschedule", auth.Require(identity.RoleUser, s.rescheduleBooking))
	mux.HandleFunc("GET /bookings/my", auth.Require(identity.RoleUser, s.myBookings))
	mux.HandleFunc("GET /bookings/my/calendar.ics", auth.Require(identity.RoleUser, s.calendar))
	mux.HandleFunc("GET /bookings/list", auth.Require(identity.RoleAdmin, s.listBookings))
	return mux
}
