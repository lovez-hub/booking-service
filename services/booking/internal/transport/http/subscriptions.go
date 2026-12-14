package httpapi

import (
	"context"
	"net/http"
	"time"

	"room-booking/internal/identity"
	"room-booking/services/booking/internal/domain"
)

type WaitlistService interface {
	Subscribe(context.Context, string, time.Time, domain.RoomFilter) (domain.Subscription, error)
	Subscriptions(context.Context, string) ([]domain.Subscription, error)
	Unsubscribe(context.Context, string, string) error
	Notifications(context.Context, string) ([]domain.AvailabilityNotice, error)
}

func (s *server) mountWaitlist(mux *http.ServeMux, auth *identity.Authorization) {
	mux.HandleFunc("POST /subscriptions", auth.Require(identity.RoleUser, s.subscribe))
	mux.HandleFunc("GET /subscriptions", auth.Require(identity.RoleUser, s.listSubscriptions))
	mux.HandleFunc("DELETE /subscriptions/{subscriptionId}", auth.Require(identity.RoleUser, s.unsubscribe))
	mux.HandleFunc("GET /notifications", auth.Require(identity.RoleUser, s.notifications))
}

func (s *server) subscribe(w http.ResponseWriter, r *http.Request, user string) {
	var input struct {
		Start time.Time `json:"start"`
		domain.RoomFilter
	}
	if !decode(w, r, &input) {
		return
	}
	sub, err := s.waitlist.Subscribe(r.Context(), user, input.Start, input.RoomFilter)
	respond(w, http.StatusCreated, "subscription", sub, err)
}

func (s *server) listSubscriptions(w http.ResponseWriter, r *http.Request, user string) {
	subs, err := s.waitlist.Subscriptions(r.Context(), user)
	respond(w, http.StatusOK, "subscriptions", subs, err)
}

func (s *server) unsubscribe(w http.ResponseWriter, r *http.Request, user string) {
	id, ok := pathID(w, r, "subscriptionId")
	if !ok {
		return
	}
	if err := s.waitlist.Unsubscribe(r.Context(), user, id); err != nil {
		serviceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) notifications(w http.ResponseWriter, r *http.Request, user string) {
	notices, err := s.waitlist.Notifications(r.Context(), user)
	respond(w, http.StatusOK, "notifications", notices, err)
}
