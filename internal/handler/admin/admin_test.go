package admin

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/model"
)

func TestChangedSettings(t *testing.T) {
	old := &model.Settings{WarningLimit: -1000, SMTPPassword: "secret", SMTPHost: "a"}
	updated := *old
	if got := changedSettings(old, &updated); len(got) != 0 {
		t.Errorf("no change: %v", got)
	}
	updated.WarningLimit = -2000
	updated.SMTPPassword = "new-secret"
	updated.SMTPHost = "b"
	got := changedSettings(old, &updated)
	want := []string{"warning_limit", "smtp_host", "smtp_password"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("changed = %v, want %v", got, want)
	}
	for _, name := range got {
		if strings.Contains(name, "secret") {
			t.Errorf("secret leaked into %q", name)
		}
	}
}

func TestSettingsAmount(t *testing.T) {
	if v, err := settingsAmount("-10,00", true, "Warnlimit"); err != nil || v != -1000 {
		t.Errorf("signed: %d %v", v, err)
	}
	if _, err := settingsAmount("-10,00", false, "Ausgabelimit"); err == nil {
		t.Error("negative hard limit must be rejected")
	}
	for _, bad := range []string{"inf", "NaN", "1e300", "0x10", "", "999999999999999999999"} {
		_, err := settingsAmount(bad, true, "X")
		var ve *handler.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%q: want ValidationError, got %v", bad, err)
		}
	}
	_, err := settingsAmount("1.000", false, "Ausgabelimit")
	if err == nil || !strings.Contains(err.Error(), "mehrdeutig") {
		t.Errorf("ambiguous: %v", err)
	}
}

func TestParsePrice(t *testing.T) {
	if v, err := parsePrice("1,50", "Preis"); err != nil || v != 150 {
		t.Errorf("%d %v", v, err)
	}
	for _, bad := range []string{"0", "0,00", "-1", "inf", "abc", "", "100000"} {
		if _, err := parsePrice(bad, "Preis"); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestParseMenuBatchPrice(t *testing.T) {
	if v, w := parseMenuBatchPrice(" 2,50 "); v != 250 || w != "" {
		t.Errorf("%d %q", v, w)
	}
	for _, bad := range []string{"", "inf", "NaN", "0", "1.000", "-3"} {
		if _, w := parseMenuBatchPrice(bad); w == "" {
			t.Errorf("%q accepted", bad)
		}
	}
}
