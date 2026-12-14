package httpapi_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/repository"
	"room-booking/services/booking/internal/transport/http"
	"room-booking/services/booking/internal/usecase"
)

const (
	roomID    = "7e5facaa-25df-4de3-a87f-88954d4f92f6"
	slotID    = "dd80ed29-15de-4451-bdfe-1a663ec75819"
	bookingID = "6a39285d-7ecb-4a56-a905-af1c686ca8cd"
)

type storeStub struct {
	repository.MeetingRepository
	err                       error
	room                      domain.RoomInput
	schedule                  domain.Schedule
	date                      time.Time
	userID, slotID, bookingID string
	page, pageSize            int
}

func (s *storeStub) Alternatives(context.Context, time.Time, time.Time, domain.RoomFilter, int) ([]domain.RoomMatch, error) {
	return nil, s.err
}

func (s *storeStub) Reschedule(context.Context, string, string, string, string) (domain.Booking, error) {
	return domain.Booking{}, s.err
}

func (s *storeStub) CreateRoom(_ context.Context, in domain.RoomInput) (domain.Room, error) {
	s.room = in
	return domain.Room{ID: roomID, RoomInput: in}, s.err
}
func (s *storeStub) Rooms(context.Context, domain.RoomFilter) ([]domain.Room, error) {
	return nil, s.err
}
func (s *storeStub) Search(context.Context, time.Time, domain.RoomFilter) ([]domain.RoomMatch, error) {
	return nil, s.err
}
func (s *storeStub) CreateSchedule(_ context.Context, in domain.Schedule) (domain.Schedule, error) {
	s.schedule = in
	return in, s.err
}
func (s *storeStub) GetSchedule(context.Context, string) (domain.Schedule, error) {
	return s.schedule, s.err
}
func (s *storeStub) UpdateSchedule(_ context.Context, in domain.Schedule) (domain.Schedule, error) {
	s.schedule = in
	return in, s.err
}
func (s *storeStub) Slots(_ context.Context, _ string, date time.Time) ([]domain.Slot, error) {
	s.date = date
	return nil, s.err
}
func (s *storeStub) CreateBooking(_ context.Context, user string, req domain.BookingRequest) (domain.Booking, error) {
	s.userID, s.slotID = user, req.SlotID
	return domain.Booking{ID: bookingID, UserID: user, SlotID: req.SlotID, Status: "active"}, s.err
}
func (s *storeStub) CancelBooking(_ context.Context, user, id string) (domain.Booking, error) {
	s.userID, s.bookingID = user, id
	return domain.Booking{ID: id, UserID: user, SlotID: slotID, Status: "cancelled"}, s.err
}
func (s *storeStub) MyBookings(_ context.Context, user string, _ bool) ([]domain.PersonalBookingDetails, error) {
	s.userID = user
	return nil, s.err
}
func (s *storeStub) Bookings(_ context.Context, page, size int) ([]domain.BookingDetails, int, error) {
	s.page, s.pageSize = page, size
	return nil, 12, s.err
}

func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func testHandler(t *testing.T, s *storeStub) http.Handler {
	t.Helper()
	auth := httpapi.AuthConfig{SigningKey: testKey(t), Demo: true}
	return httpapi.New(usecase.NewRooms(s), usecase.NewBookings(s), nil, nil, nil, auth)
}

func request(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, want, w.Body.String())
	}
}

func login(t *testing.T, h http.Handler, role string) string {
	t.Helper()
	w := request(h, "POST", "/dummyLogin", "", `{"role":"`+role+`"}`)
	status(t, w, 200)
	var response struct{ Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Token == "" {
		t.Fatalf("invalid token response: %s", w.Body)
	}
	return response.Token
}

func TestDummyLogin(t *testing.T) {
	key := testKey(t)
	h := httpapi.New(nil, nil, nil, nil, nil, httpapi.AuthConfig{SigningKey: key, Demo: true})
	for role, id := range map[string]string{"admin": domain.AdminID, "user": domain.UserID} {
		t.Run(role, func(t *testing.T) {
			for range 2 {
				raw := login(t, h, role)
				token, err := jwt.Parse(raw, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired())
				if err != nil {
					t.Fatal(err)
				}
				claims := token.Claims.(jwt.MapClaims)
				if claims["role"] != role || claims["user_id"] != id {
					t.Fatalf("unexpected claims %v", claims)
				}
			}
		})
	}
	status(t, request(h, "GET", "/_info?probe=1", "", ""), 200)
}

func TestAuthorization(t *testing.T) {
	h := testHandler(t, &storeStub{})
	admin, user := login(t, h, "admin"), login(t, h, "user")
	for _, tt := range []struct{ method, path, wrongToken string }{
		{"POST", "/rooms/create", user}, {"POST", "/rooms/" + roomID + "/schedule/create", user},
		{"GET", "/rooms/" + roomID + "/schedule", user}, {"PUT", "/rooms/" + roomID + "/schedule", user},
		{"GET", "/bookings/list", user}, {"POST", "/bookings/create", admin},
		{"POST", "/bookings/" + bookingID + "/cancel", admin}, {"GET", "/bookings/my", admin},
	} {
		t.Run(tt.path, func(t *testing.T) {
			status(t, request(h, tt.method, tt.path, "", ""), 401)
			status(t, request(h, tt.method, tt.path, tt.wrongToken, ""), 403)
		})
	}
}

func TestHandlers(t *testing.T) {
	s := &storeStub{}
	h := testHandler(t, s)
	admin, user := login(t, h, "admin"), login(t, h, "user")
	w := request(h, "POST", "/rooms/create", admin, `{"name":"Orion","description":null,"capacity":8}`)
	status(t, w, 201)
	if s.room.Name != "Orion" || s.room.Capacity == nil || *s.room.Capacity != 8 || !strings.Contains(w.Body.String(), roomID) {
		t.Fatalf("unexpected room %s", w.Body)
	}
	w = request(h, "POST", "/rooms/"+roomID+"/schedule/create", admin, `{"roomId":"`+roomID+`","daysOfWeek":[7,1,1],"startTime":"9:05","endTime":"9:25"}`)
	status(t, w, 201)
	if s.schedule.RoomID != roomID || s.schedule.StartTime != "09:05" || s.schedule.EndTime != "09:25" || len(s.schedule.DaysOfWeek) != 2 {
		t.Fatalf("unexpected schedule %+v", s.schedule)
	}
	schedulePath := "/rooms/" + roomID + "/schedule"
	status(t, request(h, "PUT", schedulePath, admin, `{"roomId":"`+roomID+`","daysOfWeek":[2],"startTime":"11:00","endTime":"12:30"}`), 200)
	w = request(h, "GET", schedulePath, admin, "")
	status(t, w, 200)
	if !strings.Contains(w.Body.String(), `"startTime":"11:00"`) || !strings.Contains(w.Body.String(), `"daysOfWeek":[2]`) {
		t.Fatalf("unexpected saved schedule %s", w.Body)
	}
	for _, token := range []string{admin, user} {
		for path, field := range map[string]string{"/rooms/list": "rooms", "/rooms/" + roomID + "/slots/list?date=2030-01-02": "slots"} {
			w = request(h, "GET", path, token, "")
			status(t, w, 200)
			if strings.TrimSpace(w.Body.String()) != `{"`+field+`":[]}` {
				t.Fatalf("unexpected %s", w.Body)
			}
		}
	}
	if s.date.Format(time.DateOnly) != "2030-01-02" || s.date.Location() != time.UTC {
		t.Fatalf("unexpected date %s", s.date)
	}
	w = request(h, "POST", "/bookings/create", user, `{"slotId":"`+slotID+`","userId":"`+domain.AdminID+`"}`)
	status(t, w, 201)
	if s.userID != domain.UserID || s.slotID != slotID || !strings.Contains(w.Body.String(), `"status":"active"`) {
		t.Fatalf("unexpected booking %s", w.Body)
	}
	for range 2 {
		w = request(h, "POST", "/bookings/"+bookingID+"/cancel", user, "")
		status(t, w, 200)
		if s.bookingID != bookingID || s.userID != domain.UserID || !strings.Contains(w.Body.String(), `"status":"cancelled"`) {
			t.Fatalf("unexpected cancellation %s", w.Body)
		}
	}
	w = request(h, "GET", "/bookings/my", user, "")
	status(t, w, 200)
	if s.userID != domain.UserID || strings.TrimSpace(w.Body.String()) != `{"bookings":[]}` {
		t.Fatal(w.Body)
	}
	for _, tt := range []struct {
		query      string
		page, size int
	}{{"", 1, 20}, {"?page=2&pageSize=3", 2, 3}} {
		w = request(h, "GET", "/bookings/list"+tt.query, admin, "")
		status(t, w, 200)
		var result struct {
			Bookings   []domain.BookingDetails
			Pagination struct{ Page, PageSize, Total int }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if s.page != tt.page || s.pageSize != tt.size || result.Bookings == nil || result.Pagination.Page != tt.page || result.Pagination.PageSize != tt.size || result.Pagination.Total != 12 {
			t.Fatalf("unexpected page: %s", w.Body)
		}
	}
}

func TestDomainErrors(t *testing.T) {
	const createBody = `{"slotId":"` + slotID + `"}`
	const scheduleBody = `{"roomId":"` + roomID + `","daysOfWeek":[1],"startTime":"09:00","endTime":"10:00"}`
	for _, tt := range []struct {
		method, path, role, body string
		err                      error
		status                   int
		code                     string
	}{
		{"GET", "/rooms/" + roomID + "/slots/list?date=2030-01-02", "user", "", domain.ErrRoomNotFound, 404, "ROOM_NOT_FOUND"},
		{"POST", "/bookings/create", "user", createBody, domain.ErrSlotNotFound, 404, "SLOT_NOT_FOUND"},
		{"POST", "/bookings/" + bookingID + "/cancel", "user", "", domain.ErrBookingNotFound, 404, "BOOKING_NOT_FOUND"},
		{"POST", "/rooms/" + roomID + "/schedule/create", "admin", scheduleBody, domain.ErrScheduleExists, 409, "SCHEDULE_EXISTS"},
		{"GET", "/rooms/" + roomID + "/schedule", "admin", "", domain.ErrScheduleNotFound, 404, "SCHEDULE_NOT_FOUND"},
		{"PUT", "/rooms/" + roomID + "/schedule", "admin", scheduleBody, domain.ErrScheduleConflict, 409, "SCHEDULE_CONFLICT"},
		{"POST", "/bookings/create", "user", createBody, domain.ErrSlotBooked, 409, "SLOT_ALREADY_BOOKED"},
		{"POST", "/bookings/" + bookingID + "/cancel", "user", "", domain.ErrForbidden, 403, "FORBIDDEN"},
		{"POST", "/bookings/create", "user", createBody, domain.ErrPastSlot, 400, "INVALID_REQUEST"},
		{"GET", "/bookings/list", "admin", "", errors.New("private database error"), 500, "INTERNAL_ERROR"},
	} {
		t.Run(tt.code, func(t *testing.T) {
			h := testHandler(t, &storeStub{err: tt.err})
			w := request(h, tt.method, tt.path, login(t, h, tt.role), tt.body)
			status(t, w, tt.status)
			var body struct {
				Error struct{ Code, Message string }
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Error.Code != tt.code || body.Error.Message == "" || strings.Contains(body.Error.Message, "private") {
				t.Fatalf("unexpected error: %s", w.Body)
			}
		})
	}
}

func TestInvalidRequests(t *testing.T) {
	h := testHandler(t, &storeStub{})
	admin, user := login(t, h, "admin"), login(t, h, "user")
	const schedulePath = "/rooms/" + roomID + "/schedule/create"
	const scheduleBody = `{"roomId":"` + roomID + `","daysOfWeek":[1],"startTime":"09:00","endTime":"10:00"}`
	for _, tt := range []struct{ name, method, path, token, body string }{
		{"unknown role", "POST", "/dummyLogin", "", `{"role":"manager"}`},
		{"body missing", "POST", "/dummyLogin", "", ""},
		{"trailing data", "POST", "/dummyLogin", "", `{"role":"admin"} []`},
		{"empty room name", "POST", "/rooms/create", admin, `{"name":" "}`},
		{"negative capacity", "POST", "/rooms/create", admin, `{"name":"A","capacity":-1}`},
		{"null in description", "POST", "/rooms/create", admin, `{"name":"A","description":"\u0000"}`},
		{"schedule invalid room ID", "POST", "/rooms/invalid/schedule/create", admin, scheduleBody},
		{"schedule missing room ID", "POST", schedulePath, admin, `{"daysOfWeek":[1],"startTime":"09:00","endTime":"10:00"}`},
		{"schedule room mismatch", "POST", schedulePath, admin, strings.Replace(scheduleBody, roomID, slotID, 1)},
		{"schedule invalid json", "POST", schedulePath, admin, "["},
		{"null weekdays", "POST", schedulePath, admin, strings.Replace(scheduleBody, "[1]", "null", 1)},
		{"schedule invalid weekday", "POST", schedulePath, admin, strings.Replace(scheduleBody, "[1]", "[8]", 1)},
		{"schedule invalid clock", "POST", schedulePath, admin, strings.Replace(scheduleBody, "09:00", "24:00", 1)},
		{"schedule end before start", "POST", schedulePath, admin, strings.Replace(scheduleBody, "10:00", "08:00", 1)},
		{"missing slots date", "GET", "/rooms/" + roomID + "/slots/list", user, ""},
		{"invalid slots date", "GET", "/rooms/" + roomID + "/slots/list?date=2030-02-31", user, ""},
		{"invalid slots room", "GET", "/rooms/bad/slots/list?date=2030-01-02", user, ""},
		{"missing slot ID", "POST", "/bookings/create", user, `{}`},
		{"malformed slot ID", "POST", "/bookings/create", user, `{"slotId":"` + strings.Repeat("x", 36) + `"}`},
		{"booking invalid json", "POST", "/bookings/create", user, "["},
		{"cancel invalid ID", "POST", "/bookings/bad/cancel", user, ""},
		{"bad page", "GET", "/bookings/list?page=a", admin, ""},
		{"blank page", "GET", "/bookings/list?page=", admin, ""},
		{"bad page size", "GET", "/bookings/list?pageSize=101", admin, ""},
		{"negative page size", "GET", "/bookings/list?pageSize=-1", admin, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := request(h, tt.method, tt.path, tt.token, tt.body)
			status(t, w, 400)
			var body struct {
				Error struct{ Code, Message string }
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Error.Code != "INVALID_REQUEST" || body.Error.Message == "" {
				t.Fatalf("unexpected error %s", w.Body)
			}
		})
	}
}
