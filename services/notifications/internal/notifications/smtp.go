package notifications

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

type smtpSender struct {
	addr, from, username, password string
	requireTLS                     bool
	publicURL                      *url.URL
}

func (s smtpSender) send(ctx context.Context, d *delivery) error {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", s.addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return err
		}
	}
	host, _, err := net.SplitHostPort(s.addr)
	if err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	} else if s.requireTLS || s.username != "" {
		return errors.New("SMTP relay does not advertise required STARTTLS")
	}
	if s.username != "" {
		if err := client.Auth(smtp.PlainAuth("", s.username, s.password, host)); err != nil {
			return err
		}
	}
	if err := client.Mail(s.from); err != nil {
		return err
	}
	if err := client.Rcpt(d.Recipient); err != nil {
		return err
	}
	data, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := data.Write(s.message(d)); err != nil {
		return err
	}
	// DATA's final reply acknowledges the mail. A lost QUIT reply after this
	// point must not cause another attempt.
	return data.Close()
}

func (s smtpSender) message(d *delivery) []byte {
	subject := "Освободилась переговорная"
	messageID := "availability." + d.ID
	if e := d.Closure; e != nil {
		subject = "Переговорная закрыта на время вашей встречи"
		messageID = "closure." + e.ClosureID + "." + e.BookingID
	}
	var message bytes.Buffer
	fmt.Fprintf(&message, "From: %s\r\nTo: %s\r\nDate: %s\r\n", s.from, d.Recipient, time.Now().UTC().Format(time.RFC1123Z))
	fmt.Fprintf(&message, "Message-ID: <%s@room-booking.invalid>\r\n", messageID)
	fmt.Fprintf(&message, "Subject: %s\r\n", mime.QEncoding.Encode("UTF-8", subject))
	message.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	// User-supplied room names stay inside the encoded text body.
	body := quotedprintable.NewWriter(&message)
	const stamp = "2006-01-02 15:04"
	if e := d.Closure; e != nil {
		link := s.publicURL.JoinPath("/")
		link.Fragment = "bookings/" + e.BookingID
		room := strings.Join(strings.Fields(e.RoomName), " ")
		reason := strings.Join(strings.Fields(e.Reason), " ")
		_, _ = fmt.Fprintf(body, "На время вашей встречи в переговорной «%s» было объявлено закрытие.\r\nВстреча: %s — %s UTC.\r\nЗакрытие: %s — %s UTC.\r\nПричина: %s\r\n\r\nОткройте бронь, чтобы проверить её текущее состояние. До начала встречи можно выбрать замену.\r\n%s\r\n",
			room, e.SlotStart.UTC().Format(stamp), e.SlotEnd.UTC().Format(stamp), e.ClosureStart.UTC().Format(stamp), e.ClosureEnd.UTC().Format(stamp), reason, link)
	} else {
		room := strings.Join(strings.Fields(d.RoomName), " ")
		_, _ = fmt.Fprintf(body, "По вашей подписке найден свободный слот.\r\nПереговорная: %s\r\nНачало: %s UTC\r\n\r\nПроверить доступность и забронировать:\r\n%s\r\n",
			room, d.SlotStart.UTC().Format(stamp), s.publicURL.JoinPath("slots", d.SlotID, "book"))
	}
	_ = body.Close() // bytes.Buffer writes always succeed.
	return message.Bytes()
}
