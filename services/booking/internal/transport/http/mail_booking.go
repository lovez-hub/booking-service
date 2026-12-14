package httpapi

import (
	_ "embed"
	"errors"
	"html/template"
	"net/http"

	"github.com/google/uuid"

	"room-booking/internal/identity"
	"room-booking/services/booking/internal/domain"
)

//go:embed mail_booking.html
var mailBookingHTML string
var mailBookingPage = template.Must(template.New("slot").Parse(mailBookingHTML))

// A mail scanner can follow the link. Only an explicit authenticated form
// submission creates a booking. The page carries no bearer token or email.
func (s *server) mailBooking(w http.ResponseWriter, r *http.Request) {
	slot, ok := pathID(w, r, "slotId")
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	render := func(key, booking, message string, status int) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_ = mailBookingPage.Execute(w, struct{ Key, Booking, Message string }{key, booking, message})
	}
	if r.Method != http.MethodPost {
		render(uuid.NewString(), "", "", http.StatusOK)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		invalid(w, "invalid form")
		return
	}
	key, ok := canonicalID(r.PostForm.Get("requestKey"))
	if !ok {
		invalid(w, "invalid request key")
		return
	}
	account, err := s.accounts.Login(r.Context(), r.PostForm.Get("email"), r.PostForm.Get("password"))
	if errors.Is(err, domain.ErrInvalidCredentials) {
		render(key, "", "Проверьте почту и пароль.", http.StatusUnauthorized)
		return
	}
	if err != nil {
		serviceError(w, err)
		return
	}
	if account.Role != identity.RoleUser {
		render("", "", "Забронировать встречу может сотрудник с ролью user.", http.StatusForbidden)
		return
	}
	b, err := s.bookings.CreateBooking(r.Context(), account.UserID, domain.BookingRequest{SlotID: slot, IdempotencyKey: "mail:" + key})
	switch {
	case errors.Is(err, domain.ErrRoomClosed):
		render("", "", "Комната закрыта на ремонт в это время.", http.StatusConflict)
		return
	case errors.Is(err, domain.ErrSlotBooked):
		render("", "", "Этот слот уже заняли.", http.StatusConflict)
		return
	case errors.Is(err, domain.ErrPastSlot):
		render("", "", "Время начала встречи уже прошло.", http.StatusBadRequest)
		return
	case errors.Is(err, domain.ErrSlotNotFound):
		render("", "", "Слот не найден.", http.StatusNotFound)
		return
	}
	if err != nil {
		serviceError(w, err)
		return
	}
	render("", b.ID, "", http.StatusCreated)
}
