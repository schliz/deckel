// Package reminders sends balance reminder emails to active users whose
// balance is below the warning or hard spending limit. It is free of HTTP
// context so it can run in a background goroutine or a scheduled job.
package reminders

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"text/template"

	"github.com/schliz/deckel/internal/mail"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/money"
	"github.com/schliz/deckel/internal/store"
)

// Limit types accepted by Count and Send.
const (
	LimitWarning = "warning"
	LimitHard    = "hard"
)

// ErrInvalidType is returned for an unknown limit type.
var ErrInvalidType = errors.New("invalid limit type")

// Sender sends one email. *mail.Mailer satisfies it.
type Sender interface {
	Send(to, subject, body string) error
}

// Threshold returns the balance below which users are reminded.
func Threshold(settings *model.Settings, limitType string) (int64, error) {
	switch limitType {
	case LimitWarning:
		return settings.WarningLimit, nil
	case LimitHard:
		return -settings.HardSpendingLimit, nil
	}
	return 0, ErrInvalidType
}

// ParseTemplate parses the email body template.
func ParseTemplate(text string) (*template.Template, error) {
	return template.New("email").Parse(text)
}

// Recipients lists the active users below the threshold for limitType.
func Recipients(ctx context.Context, db store.DBTX, settings *model.Settings, limitType string) ([]model.UserWithBalance, error) {
	threshold, err := Threshold(settings, limitType)
	if err != nil {
		return nil, err
	}
	users, err := store.ListActiveUsersWithBalance(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	var out []model.UserWithBalance
	for _, u := range users {
		if u.Balance < threshold {
			out = append(out, u)
		}
	}
	return out, nil
}

// Count returns how many users would receive a reminder.
func Count(ctx context.Context, db store.DBTX, limitType string) (int, error) {
	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return 0, fmt.Errorf("get settings: %w", err)
	}
	rcpts, err := Recipients(ctx, db, settings, limitType)
	if err != nil {
		return 0, err
	}
	return len(rcpts), nil
}

// Send mails every recipient and returns how many mails were sent and how many
// failed. The template is parsed once up front; an invalid template is an
// error before anything is sent.
func Send(ctx context.Context, db store.DBTX, limitType string) (sent, failed int, err error) {
	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return 0, 0, fmt.Errorf("get settings: %w", err)
	}
	rcpts, err := Recipients(ctx, db, settings, limitType)
	if err != nil {
		return 0, 0, err
	}
	return SendTo(ctx, NewMailer(settings), settings, rcpts)
}

// NewMailer builds the SMTP mailer from the stored settings.
func NewMailer(settings *model.Settings) *mail.Mailer {
	return &mail.Mailer{
		Host:     settings.SMTPHost,
		Port:     strconv.Itoa(settings.SMTPPort),
		Username: settings.SMTPUser,
		Password: settings.SMTPPassword,
		From:     settings.SMTPFrom,
		FromName: settings.SMTPFromName,
	}
}

// SendTo mails the given recipients through sender.
func SendTo(ctx context.Context, sender Sender, settings *model.Settings, rcpts []model.UserWithBalance) (sent, failed int, err error) {
	tmpl, err := ParseTemplate(settings.EmailTemplate)
	if err != nil {
		return 0, 0, fmt.Errorf("parse email template: %w", err)
	}
	for _, u := range rcpts {
		if ctx.Err() != nil {
			failed += len(rcpts) - sent - failed
			return sent, failed, ctx.Err()
		}
		var buf bytes.Buffer
		data := map[string]string{
			"Name":      u.FullName,
			"FirstName": u.GivenName,
			"Balance":   money.Format(u.Balance),
		}
		if err := tmpl.Execute(&buf, data); err != nil {
			slog.Error("reminders: render template", "user_id", u.ID, "error", err)
			failed++
			continue
		}
		if err := sender.Send(u.Email, settings.EmailSubject, buf.String()); err != nil {
			slog.Error("reminders: send", "user_id", u.ID, "error", err)
			failed++
			continue
		}
		sent++
	}
	return sent, failed, nil
}
