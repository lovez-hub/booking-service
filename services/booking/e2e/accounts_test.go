//go:build integration

package e2e_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"room-booking/services/booking/internal/app"
	"room-booking/services/booking/internal/config"
	"room-booking/services/booking/internal/domain"
)

func TestLocalAdminCreation(t *testing.T) {
	f := newFixture(t)
	db, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil || (db.Scheme != "postgres" && db.Scheme != "postgresql") {
		t.Fatal("expected a PostgreSQL test URL")
	}
	q := db.Query()
	q.Set("search_path", f.namespace)
	db.RawQuery = q.Encode()
	cfg := config.Config{DatabaseURL: db.String()}
	password := uuid.NewString()
	const email = "local-admin@example.test"
	if err := app.CreateAdmin(t.Context(), cfg, email, password); err != nil {
		t.Fatal(err)
	}
	if err := app.CreateAdmin(t.Context(), cfg, strings.ToUpper(email), uuid.NewString()); !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatal("a retry must not overwrite credentials")
	}
	var result struct{ Token string }
	login := fmt.Sprintf(`{"email":%q,"password":%q}`, email, password)
	decode(t, f.call("POST", "/login", "", login), 200, &result)
	decode(t, f.call("POST", f.schedule, result.Token, f.scheduleBody()), 201, nil)
	const employee = "existing-user@example.test"
	body := fmt.Sprintf(`{"email":%q,"password":%q,"role":"user"}`, employee, password)
	decode(t, f.call("POST", "/register", "", body), 201, nil)
	if err := app.CreateAdmin(t.Context(), cfg, employee, uuid.NewString()); !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatal("an existing employee must not be promoted")
	}
	login = fmt.Sprintf(`{"email":%q,"password":%q}`, employee, password)
	decode(t, f.call("POST", "/login", "", login), 200, &result)
	checkError(t, f.call("POST", f.schedule, result.Token, f.scheduleBody()), 403, "FORBIDDEN")
}

func TestRegisteredUsersOwnTheirBookings(t *testing.T) {
	f := newFixture(t)
	login := func(email, password string) string {
		t.Helper()
		var result struct{ Token string }
		body := fmt.Sprintf(`{"email":%q,"password":%q}`, email, password)
		decode(t, f.call("POST", "/login", "", body), 200, &result)
		if result.Token == "" {
			t.Fatal("login did not return a JWT")
		}
		return result.Token
	}
	register := func(email, role, password string) string {
		t.Helper()
		body := fmt.Sprintf(`{"email":%q,"role":%q,"password":%q}`, email, role, password)
		var result struct {
			User struct {
				ID, Email, Role string
				CreatedAt       time.Time
			}
		}
		decode(t, f.call("POST", "/register", "", body), 201, &result)
		if _, err := uuid.Parse(result.User.ID); err != nil || result.User.Email != strings.ToLower(email) || result.User.Role != role || result.User.CreatedAt.IsZero() {
			t.Fatal("unexpected registered user")
		}
		return result.User.ID
	}
	password := uuid.NewString()
	aliceID := register("Alice@Example.test", "user", password)
	bobPassword := uuid.NewString()
	bobID := register("bob@example.test", "user", bobPassword)
	adminPassword := uuid.NewString()
	register("manager@example.test", "admin", adminPassword)
	if aliceID == bobID {
		t.Fatal("registered accounts share an identity")
	}
	var hash []byte
	err := f.pool.QueryRow(t.Context(), "SELECT password_hash FROM users WHERE id = $1", aliceID).Scan(&hash)
	if err != nil || bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil {
		t.Fatal("expected a bcrypt credential")
	}
	alice := login("ALICE@example.test", password)
	bob := login("bob@example.test", bobPassword)
	manager := login("manager@example.test", adminPassword)
	decode(t, f.call("POST", f.schedule, manager, f.scheduleBody()), 201, nil)
	day := time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly)
	slots := readSlots(t, f.call("GET", f.slots+day, alice, ""))
	body := fmt.Sprintf(`{"slotId":%q}`, slots[0].ID)
	headers := http.Header{"Idempotency-Key": {"first-meeting"}}
	b := readBooking(t, f.callWithHeaders("POST", "/bookings/create", alice, body, headers), 201)
	if b.UserID != aliceID {
		t.Fatal("booking owner does not match registered user")
	}
	checkError(t, f.callWithHeaders("POST", "/bookings/create", bob, body, headers), 409, "SLOT_ALREADY_BOOKED")
	checkError(t, f.call("POST", "/bookings/"+b.ID+"/cancel", bob, ""), 403, "FORBIDDEN")
	var mine struct{ Bookings []booking }
	decode(t, f.call("GET", "/bookings/my", bob, ""), 200, &mine)
	if len(mine.Bookings) != 0 {
		t.Fatal("another user can see Alice's booking")
	}
	decode(t, f.call("POST", "/bookings/"+b.ID+"/cancel", alice, ""), 200, nil)
	second := readBooking(t, f.callWithHeaders("POST", "/bookings/create", bob, body, headers), 201)
	if second.ID == b.ID || second.UserID != bobID {
		t.Fatal("the same request key must be independent across accounts")
	}
}

func TestRegistrationAndLoginFailures(t *testing.T) {
	f := newFixture(t)
	body := `{"email":"new@example.test","password":"testing-password","role":"user"}`
	created := 0
	for _, response := range concurrent(func() *httpResult {
		return f.call("POST", "/register", "", body)
	}) {
		if response.code == 201 {
			created++
		} else {
			checkError(t, response, 400, "INVALID_REQUEST")
		}
	}
	if created != 1 {
		t.Fatalf("%d successful registrations for one email", created)
	}
	for _, input := range []string{
		strings.Replace(body, "new@", "NeW@", 1),
		strings.Replace(body, "new@", "user@", 1),
		strings.Replace(body, "new@example.test", "not-an-email", 1),
		strings.Replace(body, "testing-password", strings.Repeat("a", 73), 1),
	} {
		checkError(t, f.call("POST", "/register", "", input), 400, "INVALID_REQUEST")
	}
	for _, email := range []string{"new@example.test", "unknown@example.test", "user@example.test"} {
		checkError(t, f.call("POST", "/login", "", fmt.Sprintf(`{"email":%q,"password":"wrong"}`, email)), 401, "UNAUTHORIZED")
	}
}
