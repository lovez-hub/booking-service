package web

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"room-booking/internal/identity"
)

func TestBookingProxy(t *testing.T) {
	const payload = `{"slotId":"example"}`
	booking := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/bookings/create" {
			t.Errorf("unexpected booking request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("Idempotency-Key") != "request-1" {
			t.Error("authorization or idempotency header missing")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != payload {
			t.Error("unexpected request body")
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer booking.Close()
	target, err := url.Parse(booking.URL)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/bookings/create", strings.NewReader(payload))
	request.Header.Set("Authorization", "Bearer test")
	request.Header.Set("Idempotency-Key", "request-1")
	response := httptest.NewRecorder()
	Handler(target, target).ServeHTTP(response, request)
	if response.Code != http.StatusCreated || response.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("unexpected proxy response %d %v", response.Code, response.Header())
	}
}

func TestBrowserRoutes(t *testing.T) {
	unused := &url.URL{Scheme: "http", Host: "unused.invalid"}
	handler := Handler(unused, unused)
	for _, tt := range []struct {
		path string
		want int
	}{
		{"/", http.StatusOK},
		{"/_info", http.StatusOK},
		{"/api/metrics", http.StatusNotFound},
		{"/unknown.js", http.StatusNotFound},
	} {
		t.Run(tt.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if response.Code != tt.want {
				t.Errorf("status = %d, want %d", response.Code, tt.want)
			}
		})
	}
}

func TestAnalyticsAndMailProxy(t *testing.T) {
	const formPath = "/slots/a0e61e49-00ab-4360-b71d-cbf873f4a91f/book"
	booking := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != formPath {
			t.Errorf("booking received path %q", r.URL.Path)
		}
		if r.Method == http.MethodPost && r.FormValue("requestKey") != "form-key" {
			t.Error("form submission lost its body or content type")
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "form-action 'self'")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
	}))
	defer booking.Close()
	reports := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/analytics/rooms/daily" || r.URL.Query().Get("date") != "2030-07-12" || r.Header.Get("Authorization") != "Bearer report" {
			t.Error("incorrect request to reporting service")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer reports.Close()
	target, err := url.Parse(booking.URL)
	if err != nil {
		t.Fatal(err)
	}
	analytics, err := url.Parse(reports.URL)
	if err != nil {
		t.Fatal(err)
	}
	handler := Handler(target, analytics)
	report := httptest.NewRequest(http.MethodGet, "/api/analytics/rooms/daily?date=2030-07-12", nil)
	report.Header.Set("Authorization", "Bearer report")
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, report)
	if result.Code != http.StatusNoContent || result.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected report response: %d %v", result.Code, result.Header())
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		request := httptest.NewRequest(method, formPath, strings.NewReader("requestKey=form-key"))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, request)
		if result.Code != http.StatusAccepted || result.Header().Get("Referrer-Policy") != "no-referrer" ||
			result.Header().Get("Content-Security-Policy") != "form-action 'self'" || result.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s mail form response: %d %v", method, result.Code, result.Header())
		}
	}
}

func TestWebRegistration(t *testing.T) {
	const credentials = `"email":"employee@example.test","password":"test value"`
	for _, tt := range []struct {
		name string
		body string
		want int
	}{
		{"employee", `{` + credentials + `,"role":"user"}`, http.StatusCreated},
		{"default", `{` + credentials + `}`, http.StatusCreated},
		{"admin", `{` + credentials + `,"role":"admin"}`, http.StatusForbidden},
		{"unknown property", `{` + credentials + `,"permission":"admin"}`, http.StatusBadRequest},
		{"trailing data", `{` + credentials + `}{}`, http.StatusBadRequest},
		{"null", `null`, http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			booking := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.want != http.StatusCreated {
					t.Error("invalid registration reached booking")
				}
				if r.Method != http.MethodPost || r.URL.Path != "/register" {
					t.Errorf("unexpected booking request %s %s", r.Method, r.URL.Path)
				}
				var got registration
				want := registration{"employee@example.test", "test value", identity.RoleUser}
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got != want {
					t.Error("booking received incorrect registration fields")
				}
				w.WriteHeader(http.StatusCreated)
			}))
			defer booking.Close()
			target, err := url.Parse(booking.URL)
			if err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			Handler(target, target).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/register", strings.NewReader(tt.body)))
			if response.Code != tt.want || response.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("status = %d, want %d with no-store", response.Code, tt.want)
			}
		})
	}
}

func TestAdminRoutesUseBookingAuthorization(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	auth := identity.NewAuthorization(&key.PublicKey, nil, func(w http.ResponseWriter, status int, _, _ string) {
		w.WriteHeader(status)
	})
	tokens := map[string]string{}
	for _, role := range []string{identity.RoleAdmin, identity.RoleUser} {
		claims := identity.Claims{
			UserID: "8a6c472f-62d3-4702-b039-d7e16ae87e4c", Role: role,
			RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
		}
		tokens[role], err = jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
	}
	const room = "/rooms/521dc88b-78aa-42e5-907d-e3bbea14cf97"
	const schedule = room + "/schedule"
	const closures = room + "/closures"
	const closure = closures + "/82c4b598-a6eb-4205-a0c7-e1f0ec66c125"
	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/rooms/create"}, {http.MethodPost, schedule + "/create"},
		{http.MethodGet, schedule}, {http.MethodPut, schedule},
		{http.MethodGet, closures}, {http.MethodPost, closures},
		{http.MethodGet, closure + "/bookings"}, {http.MethodDelete, closure},
		{http.MethodGet, "/bookings/list"},
	} {
		t.Run(route.method+route.path, func(t *testing.T) {
			booking := httptest.NewServer(auth.Require(identity.RoleAdmin, func(w http.ResponseWriter, r *http.Request, _ string) {
				if r.Method != route.method || r.URL.Path != route.path {
					t.Errorf("unexpected booking request %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer booking.Close()
			target, err := url.Parse(booking.URL)
			if err != nil {
				t.Fatal(err)
			}
			handler := Handler(target, target)
			for role, want := range map[string]int{"": http.StatusUnauthorized, identity.RoleUser: http.StatusForbidden, identity.RoleAdmin: http.StatusNoContent} {
				request := httptest.NewRequest(route.method, "/api"+route.path, nil)
				if role != "" {
					request.Header.Set("Authorization", "Bearer "+tokens[role])
				}
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				if response.Code != want {
					t.Errorf("role %q returned %d, want %d", role, response.Code, want)
				}
			}
		})
	}
	unused := &url.URL{Scheme: "http", Host: "unused.invalid"}
	handler := Handler(unused, unused)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/dummyLogin", nil))
	if response.Code != http.StatusMethodNotAllowed && response.Code != http.StatusNotFound {
		t.Errorf("dummy login unexpectedly accessible: %d", response.Code)
	}
}
