package httpapi

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"room-booking/services/booking/internal/domain"
)

func TestCalendarEscapesTextAndFoldsUTF8(t *testing.T) {
	room := strings.Repeat("Комната 🏢,", 12) + ";\\\r\nX-NEW:bad\x07"
	zone := time.FixedZone("MSK", 3*3600)
	start := time.Date(2030, 3, 5, 14, 0, 0, 0, zone)
	entry := domain.CalendarEntry{BookingID: "123", RoomName: room, Status: "active", Start: start,
		End: start.Add(30 * time.Minute), UpdatedAt: start.AddDate(0, 0, -1), Sequence: 5}
	wire := formatCalendar([]domain.CalendarEntry{entry})
	for _, line := range strings.Split(wire, "\r\n") {
		if len(line) > 75 || !utf8.ValidString(line) || strings.ContainsAny(line, "\r\n\x07") {
			t.Fatalf("invalid physical line %q", line)
		}
	}
	logical := strings.ReplaceAll(wire, "\r\n ", "")
	wantLocation := "LOCATION:" + strings.Repeat(`Комната 🏢\,`, 12) + `\;\\\nX-NEW:bad` + "\r\n"
	for _, want := range []string{wantLocation, "DTSTART:20300305T110000Z\r\n", "DTEND:20300305T113000Z\r\n",
		"DTSTAMP:20300304T110000Z\r\n", "SEQUENCE:5\r\n", "STATUS:CONFIRMED\r\n"} {
		if !strings.Contains(logical, want) {
			t.Fatalf("missing calendar line %q", want)
		}
	}
}
