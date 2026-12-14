package notifications

import (
	"bytes"
	"io"
	"mime/quotedprintable"
	"net/mail"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestConfigAndMailContent(t *testing.T) {
	t.Setenv("KAFKA_BROKERS", "kafka:9092")
	t.Setenv("DATABASE_URL", "postgres://localhost/mail")
	t.Setenv("SMTP_FROM", "rooms@example.test")
	t.Setenv("SMTP_USERNAME", "")
	t.Setenv("SMTP_PASSWORD", "")
	t.Setenv("BOOKING_PUBLIC_URL", "https://booking.example.test/app")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	job := &delivery{ID: uuid.NewString(), SlotID: uuid.NewString(), Recipient: "one@example.test",
		RoomName: "Переговорная\r\nBcc: other@example.test", SlotStart: time.Now().Add(time.Hour)}
	msg, err := mail.ReadMessage(bytes.NewReader(cfg.smtp.message(job)))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get("Bcc") != "" || msg.Header.Get("To") != job.Recipient ||
		msg.Header.Get("Message-ID") != "<availability."+job.ID+"@room-booking.invalid>" ||
		!strings.Contains(string(body), "Переговорная") ||
		!strings.Contains(string(body), "https://booking.example.test/app/slots/"+job.SlotID+"/book") {
		t.Fatal("email headers, room detail or booking link mismatch")
	}
	t.Setenv("BOOKING_PUBLIC_URL", "https://user:pass@example.test")
	if _, err := loadConfig(); err == nil {
		t.Fatal("accepted credentials in a public link")
	}
	t.Setenv("BOOKING_PUBLIC_URL", "https://booking.example.test")
	t.Setenv("SMTP_PASSWORD", "unspecified-user")
	if _, err := loadConfig(); err == nil {
		t.Fatal("accepted incomplete SMTP credentials")
	}
}

func testURL() *url.URL { return &url.URL{Scheme: "https", Host: "booking.example.test"} }
