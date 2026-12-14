package mail

import (
	"io"
	"mime"
	"mime/quotedprintable"
	netmail "net/mail"
	"strings"
	"testing"
	"time"
)

func parse(t *testing.T, raw []byte) (*netmail.Message, string) {
	t.Helper()
	m, err := netmail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("message does not parse: %v\n%s", err, raw)
	}
	b, _ := io.ReadAll(quotedprintable.NewReader(m.Body))
	return m, string(b)
}

func TestBuildMessage(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name        string
		mailer      Mailer
		to, subject string
		body        string
		wantErr     bool
		wantSubject string
		wantFrom    string
	}{
		{"plain", Mailer{From: "bar@example.com"}, "a@example.com", "Hallo", "Text", false, "Hallo", "bar@example.com"},
		{"umlauts encoded", Mailer{From: "bar@example.com"}, "a@example.com", "Kontostand überfällig", "Grüße", false, "Kontostand überfällig", "bar@example.com"},
		{"subject injection", Mailer{From: "bar@example.com"}, "a@example.com", "Hi\r\nBcc: evil@example.com", "x", false, "HiBcc: evil@example.com", "bar@example.com"},
		{"to injection", Mailer{From: "bar@example.com"}, "a@example.com\r\nBcc: evil@example.com", "s", "x", true, "", ""},
		{"from name injection", Mailer{From: "bar@example.com", FromName: "K4\r\nBcc: evil@example.com"}, "a@example.com", "s", "x", false, "s", ""},
		{"from name encoded", Mailer{From: "bar@example.com", FromName: "Bär"}, "a@example.com", "s", "x", false, "s", `=?utf-8?q?B=C3=A4r?= <bar@example.com>`},
		{"invalid to", Mailer{From: "bar@example.com"}, "not an address", "s", "x", true, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rcpt, raw, err := tt.mailer.buildMessage(tt.to, tt.subject, tt.body, now, "abc")
			if tt.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if rcpt != "a@example.com" {
				t.Errorf("rcpt = %q", rcpt)
			}
			m, body := parse(t, raw)
			if m.Header.Get("Bcc") != "" {
				t.Errorf("header injected: %v", m.Header)
			}
			subj, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
			if err != nil || subj != tt.wantSubject {
				t.Errorf("subject = %q (%v), want %q", subj, err, tt.wantSubject)
			}
			if tt.wantFrom != "" && m.Header.Get("From") != tt.wantFrom {
				t.Errorf("from = %q, want %q", m.Header.Get("From"), tt.wantFrom)
			}
			if strings.ContainsAny(m.Header.Get("Subject"), "ü") {
				t.Error("subject not RFC 2047 encoded")
			}
			if !strings.HasSuffix(m.Header.Get("Message-Id"), ".abc@example.com>") {
				t.Errorf("message-id = %q", m.Header.Get("Message-Id"))
			}
			if d, err := m.Header.Date(); err != nil || !d.Equal(now) {
				t.Errorf("date = %v %v", d, err)
			}
			if body != tt.body {
				t.Errorf("body = %q, want %q", body, tt.body)
			}
			if m.Header.Get("Mime-Version") != "1.0" {
				t.Error("missing MIME-Version")
			}
		})
	}
}

func TestIsLoopback(t *testing.T) {
	for host, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true, "LOCALHOST": true, "mail.example.com": false, "127.0.0.2": false} {
		if isLoopback(host) != want {
			t.Errorf("isLoopback(%q) != %v", host, want)
		}
	}
}
