package httpapi

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"room-booking/services/booking/internal/domain"
)

func (s *server) calendar(w http.ResponseWriter, r *http.Request, userID string) {
	items, err := s.bookings.Calendar(r.Context(), userID)
	if err != nil {
		serviceError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="room-bookings.ics"`)
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = io.WriteString(w, formatCalendar(items))
}

const calendarTime = "20060102T150405Z"

var escapeCalendarText = strings.NewReplacer(
	"\\", "\\\\", "\r\n", "\\n", "\r", "\\n", "\n", "\\n", ",", "\\,", ";", "\\;",
)

func formatCalendar(items []domain.CalendarEntry) string {
	var out strings.Builder
	out.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Room Booking//Personal Calendar//EN\r\n")
	if len(items) == 0 {
		// RFC 5545 requires at least one component even for an empty calendar.
		out.WriteString("BEGIN:VTIMEZONE\r\nTZID:Etc/UTC\r\nBEGIN:STANDARD\r\nDTSTART:19700101T000000\r\n" +
			"TZOFFSETFROM:+0000\r\nTZOFFSETTO:+0000\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\n")
	}
	for _, event := range items {
		out.WriteString("BEGIN:VEVENT\r\n")
		calendarLine(&out, "UID:"+event.BookingID+"@room-booking")
		calendarLine(&out, "DTSTAMP:"+event.UpdatedAt.UTC().Format(calendarTime))
		calendarLine(&out, "DTSTART:"+event.Start.UTC().Format(calendarTime))
		calendarLine(&out, "DTEND:"+event.End.UTC().Format(calendarTime))
		calendarLine(&out, "SEQUENCE:"+strconv.FormatInt(event.Sequence, 10))
		room := escapeCalendarText.Replace(event.RoomName)
		calendarLine(&out, "SUMMARY:Переговорная "+room)
		calendarLine(&out, "LOCATION:"+room)
		if event.Status == "cancelled" {
			out.WriteString("STATUS:CANCELLED\r\n")
		} else {
			out.WriteString("STATUS:CONFIRMED\r\n")
		}
		out.WriteString("END:VEVENT\r\n")
	}
	out.WriteString("END:VCALENDAR\r\n")
	return out.String()
}

// RFC 5545 counts the leading continuation space towards each 75-octet line.
// Fold only on UTF-8 character boundaries and omit disallowed control bytes.
func calendarLine(out *strings.Builder, value string) {
	size := 0
	for _, r := range value {
		if r < ' ' && r != '\t' || r == 0x7f {
			continue
		}
		width := utf8.RuneLen(r)
		if size+width > 75 {
			out.WriteString("\r\n ")
			size = 1
		}
		out.WriteRune(r)
		size += width
	}
	out.WriteString("\r\n")
}
