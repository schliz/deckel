package mail

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

const (
	dialTimeout = 10 * time.Second
	// sessionTimeout bounds the whole SMTP conversation.
	sessionTimeout = 60 * time.Second
)

// Mailer sends emails via SMTP.
type Mailer struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
	FromName string
}

var headerSanitizer = strings.NewReplacer("\r", "", "\n", "")

// sanitizeHeader strips CR and LF so a value cannot inject additional headers.
func sanitizeHeader(s string) string { return headerSanitizer.Replace(s) }

// formatFrom returns the From header value, using RFC 5322 format (with
// RFC 2047 encoding of the display name) when FromName is set.
func (m *Mailer) formatFrom() string {
	from := sanitizeHeader(m.From)
	if m.FromName == "" {
		return from
	}
	return (&mail.Address{Name: sanitizeHeader(m.FromName), Address: from}).String()
}

// buildMessage assembles the RFC 5322 message. It returns the recipient
// address to use for RCPT TO and the message bytes.
func (m *Mailer) buildMessage(to, subject, body string, now time.Time, msgIDRand string) (rcpt string, msg []byte, err error) {
	addr, err := mail.ParseAddress(sanitizeHeader(to))
	if err != nil {
		return "", nil, fmt.Errorf("invalid recipient %q: %w", to, err)
	}
	subject = mime.QEncoding.Encode("utf-8", sanitizeHeader(subject))

	domain := "localhost"
	if _, d, ok := strings.Cut(sanitizeHeader(m.From), "@"); ok && d != "" {
		domain = d
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "From: %s\r\n", m.formatFrom())
	fmt.Fprintf(&buf, "To: %s\r\n", addr.Address)
	fmt.Fprintf(&buf, "Subject: %s\r\n", subject)
	fmt.Fprintf(&buf, "Date: %s\r\n", now.Format(time.RFC1123Z))
	fmt.Fprintf(&buf, "Message-ID: <%d.%s@%s>\r\n", now.UnixNano(), msgIDRand, domain)
	buf.WriteString("MIME-Version: 1.0\r\n")
	buf.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	buf.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")

	qp := quotedprintable.NewWriter(&buf)
	if _, err := qp.Write([]byte(body)); err != nil {
		return "", nil, err
	}
	if err := qp.Close(); err != nil {
		return "", nil, err
	}
	return addr.Address, buf.Bytes(), nil
}

func isLoopback(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// Send sends an email to the given recipient with the specified subject and body.
func (m *Mailer) Send(to, subject, body string) error {
	rnd := make([]byte, 8)
	if _, err := rand.Read(rnd); err != nil {
		return err
	}
	rcpt, msg, err := m.buildMessage(to, subject, body, time.Now(), hex.EncodeToString(rnd))
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(m.Host, m.Port)
	tlsConfig := &tls.Config{ServerName: m.Host}
	dialer := &net.Dialer{Timeout: dialTimeout}

	var conn net.Conn

	// Port 465 uses implicit TLS (SMTPS); all others use STARTTLS.
	if m.Port == "465" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("dial %s: %w", addr, err)
	}
	if err := conn.SetDeadline(time.Now().Add(sessionTimeout)); err != nil {
		conn.Close()
		return fmt.Errorf("set deadline: %w", err)
	}

	client, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp client: %w", err)
	}
	defer client.Close()

	if m.Port != "465" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsConfig); err != nil {
				return fmt.Errorf("starttls: %w", err)
			}
		} else if !isLoopback(m.Host) {
			return errors.New("smtp server does not offer STARTTLS; refusing to send unencrypted")
		}
	}

	// Authenticate if credentials are provided.
	if m.Username != "" {
		auth := smtp.PlainAuth("", m.Username, m.Password, m.Host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("auth: %w", err)
		}
	}

	if err := client.Mail(sanitizeHeader(m.From)); err != nil {
		return fmt.Errorf("mail from: %w", err)
	}
	if err := client.Rcpt(rcpt); err != nil {
		return fmt.Errorf("rcpt to %s: %w", rcpt, err)
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("data: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("write body: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("close data: %w", err)
	}

	return client.Quit()
}
