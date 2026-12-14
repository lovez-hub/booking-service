//go:build integration

package e2e_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestMailBookingRequiresExplicitConfirmation(t *testing.T) {
	f := newFixture(t)
	decode(t, f.call("POST", f.schedule, f.admin, f.scheduleBody()), 201, nil)
	day := time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly)
	slots := readSlots(t, f.call("GET", f.slots+day, f.user, ""))
	path := "/slots/" + slots[0].ID + "/book"
	getKey := func() string {
		t.Helper()
		page := f.call("GET", path, "", "")
		decode(t, page, 200, nil)
		key := regexp.MustCompile(`name="requestKey" value="([^"]+)"`).FindSubmatch(page.body)
		if len(key) != 2 || !strings.Contains(page.header.Get("Content-Type"), "text/html") {
			t.Fatalf("invalid booking form")
		}
		return string(key[1])
	}
	first, second := getKey(), getKey()
	if got := readSlots(t, f.call("GET", f.slots+day, f.user, "")); len(got) != len(slots) {
		t.Fatal("opening mail link reserved the slot")
	}
	email := "mail-confirm@example.test"
	password := "local-test-password"
	decode(t, f.call("POST", "/register", "", fmt.Sprintf(`{"email":%q,"password":%q,"role":"user"}`, email, password)), 201, nil)
	post := func(key, pass string) *httpResult {
		return f.callWithHeaders("POST", path, "", url.Values{"requestKey": {key}, "email": {email}, "password": {pass}}.Encode(), http.Header{"Content-Type": {"application/x-www-form-urlencoded"}})
	}
	decode(t, post(first, "incorrect"), 401, nil)
	a := post(first, password)
	b := post(first, password)
	decode(t, a, 201, nil)
	decode(t, b, 201, nil)
	if string(a.body) != string(b.body) || strings.Contains(string(b.body), password) {
		t.Fatal("confirmation replay changed the response or exposed credentials")
	}
	decode(t, post(second, password), 409, nil)
}
