package reminders

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/schliz/deckel/internal/model"
)

type fakeSender struct {
	bodies map[string]string
	failTo string
}

func (f *fakeSender) Send(to, subject, body string) error {
	if to == f.failTo {
		return errors.New("smtp down")
	}
	if f.bodies == nil {
		f.bodies = map[string]string{}
	}
	f.bodies[to] = body
	return nil
}

func TestThreshold(t *testing.T) {
	s := &model.Settings{WarningLimit: -1000, HardSpendingLimit: 2000}
	if v, _ := Threshold(s, LimitWarning); v != -1000 {
		t.Errorf("warning = %d", v)
	}
	if v, _ := Threshold(s, LimitHard); v != -2000 {
		t.Errorf("hard = %d", v)
	}
	if _, err := Threshold(s, "x"); !errors.Is(err, ErrInvalidType) {
		t.Errorf("err = %v", err)
	}
}

func TestSendTo(t *testing.T) {
	s := &model.Settings{EmailSubject: "Hi", EmailTemplate: "Hallo {{.FirstName}}, Stand: {{.Balance}}"}
	users := []model.UserWithBalance{
		{User: model.User{ID: 1, Email: "a@x", GivenName: "Anna"}, Balance: -1250},
		{User: model.User{ID: 2, Email: "b@x", GivenName: "Bob"}, Balance: -300},
	}
	f := &fakeSender{failTo: "b@x"}
	sent, failed, err := SendTo(context.Background(), f, s, users)
	if err != nil || sent != 1 || failed != 1 {
		t.Fatalf("sent=%d failed=%d err=%v", sent, failed, err)
	}
	if got := f.bodies["a@x"]; got != "Hallo Anna, Stand: -12,50 €" {
		t.Errorf("body = %q", got)
	}
}

func TestSendToInvalidTemplateFailsFast(t *testing.T) {
	s := &model.Settings{EmailTemplate: "{{.Name"}
	f := &fakeSender{}
	_, _, err := SendTo(context.Background(), f, s, []model.UserWithBalance{{User: model.User{Email: "a@x"}}})
	if err == nil || !strings.Contains(err.Error(), "template") || len(f.bodies) != 0 {
		t.Errorf("err = %v, bodies = %v", err, f.bodies)
	}
}
