// Package mail sends transactional email over SMTP with the standard
// library (merchant PLAN I-3), with the Express backend's settings
// (SMTP_HOST, SMTP_PORT, SMTP_USER, SMTP_PASS, SMTP_FROM) and its rule:
// with no SMTP_HOST, an email is logged and skipped, never an error.
package mail

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Config is the SMTP server; Host "" means log-only.
type Config struct {
	Host string
	Port int // 465 = implicit TLS; otherwise STARTTLS when offered
	User string
	Pass string
	From string
}

// Message is one email.
type Message struct {
	To      string
	Subject string
	HTML    string
	Text    string // plain-text alternative
}

// Sender sends email.
type Sender interface {
	Send(ctx context.Context, m Message) (sent bool, err error)
}

// SMTP is the standard-library Sender.
type SMTP struct{ Config Config }

// Send delivers m. With no host it logs and reports sent=false, nil.
func (s *SMTP) Send(ctx context.Context, m Message) (bool, error) {
	log := logger.FromContext(ctx)
	if s == nil || s.Config.Host == "" {
		log.Info("Email skipped (no SMTP configured)", slog.String("subject", m.Subject))
		return false, nil
	}
	if strings.ContainsAny(m.To, "\r\n") || strings.ContainsAny(m.Subject, "\r\n") {
		return false, fmt.Errorf("mail: header injection refused")
	}
	if err := s.deliver(ctx, m); err != nil {
		log.Error("Email send failed", slog.String("subject", m.Subject), slog.Any("err", err))
		return false, err
	}
	log.Info("Email sent", slog.String("subject", m.Subject))
	return true, nil
}

func (s *SMTP) deliver(ctx context.Context, m Message) error {
	c := s.Config
	port := c.Port
	if port == 0 {
		port = 587
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(port))
	d := net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if port == 465 {
		conn, err = tls.DialWithDialer(&d, "tcp", addr, &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	}
	cl, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer func() { _ = cl.Close() }()
	if port != 465 {
		if ok, _ := cl.Extension("STARTTLS"); ok {
			if err := cl.StartTLS(&tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}); err != nil {
				return err
			}
		}
	}
	if c.User != "" && c.Pass != "" {
		if err := cl.Auth(smtp.PlainAuth("", c.User, c.Pass, c.Host)); err != nil {
			return err
		}
	}
	from := c.From
	if from == "" {
		from = c.User
	}
	if err := cl.Mail(envelopeAddress(from)); err != nil {
		return err
	}
	if err := cl.Rcpt(m.To); err != nil {
		return err
	}
	w, err := cl.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(Compose(from, m)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return cl.Quit()
}

// envelopeAddress is the bare address of "Name <a@b>" or "a@b".
func envelopeAddress(from string) string {
	if i, j := strings.LastIndex(from, "<"), strings.LastIndex(from, ">"); i >= 0 && j > i {
		return from[i+1 : j]
	}
	return strings.TrimSpace(from)
}

// Compose is the RFC 5322 message: multipart/alternative when there is a
// text part, else HTML only.
func Compose(from string, m Message) []byte {
	var b strings.Builder
	h := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	h("From", from)
	h("To", m.To)
	h("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	h("MIME-Version", "1.0")
	if m.Text == "" {
		h("Content-Type", `text/html; charset="utf-8"`)
		b.WriteString("\r\n" + m.HTML)
		return []byte(b.String())
	}
	const boundary = "dailybread-alt-boundary"
	h("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	b.WriteString("\r\n--" + boundary + "\r\nContent-Type: text/plain; charset=\"utf-8\"\r\n\r\n" + m.Text)
	b.WriteString("\r\n--" + boundary + "\r\nContent-Type: text/html; charset=\"utf-8\"\r\n\r\n" + m.HTML)
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return []byte(b.String())
}
