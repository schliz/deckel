package ledger

import (
	"errors"
	"testing"
	"time"

	"github.com/schliz/deckel/internal/model"
)

func TestUnitPrice(t *testing.T) {
	item := &model.Item{PriceBarteamer: 100, PriceHelfer: 150}
	if got := UnitPrice(true, item); got != 100 {
		t.Errorf("barteamer price = %d", got)
	}
	if got := UnitPrice(false, item); got != 150 {
		t.Errorf("helfer price = %d", got)
	}
}

func TestCheckSpendingLimit(t *testing.T) {
	on := &model.Settings{HardLimitEnabled: true, HardSpendingLimit: 2000}
	off := &model.Settings{HardLimitEnabled: false, HardSpendingLimit: 2000}

	tests := []struct {
		name    string
		s       *model.Settings
		exempt  bool
		balance int64
		amount  int64
		wantErr bool
	}{
		{"well above limit", on, false, 0, -500, false},
		{"lands exactly on limit", on, false, -1500, -500, false},
		{"one cent past limit", on, false, -1500, -501, true},
		{"overshoot by max_qty*price", on, false, -1900, -1000, true},
		{"already on limit, any debit blocked", on, false, -2000, -1, true},
		{"already past limit", on, false, -2500, -100, true},
		{"limit disabled", off, false, -5000, -1000, false},
		{"exempt user", on, true, -5000, -1000, false},
		{"zero amount at limit passes", on, false, -2000, 0, false},
		{"credit never rejected", on, false, -3000, 500, false},
	}
	for _, tc := range tests {
		err := CheckSpendingLimit(tc.s, tc.exempt, tc.balance, tc.amount)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
		if err != nil {
			var le *Error
			if !errors.As(err, &le) || le.Kind != Invalid {
				t.Errorf("%s: want Invalid ledger error, got %v", tc.name, err)
			}
		}
	}
}

func TestIsBlocked(t *testing.T) {
	on := &model.Settings{HardLimitEnabled: true, HardSpendingLimit: 2000}
	if IsBlocked(on, false, -1999) {
		t.Error("-1999 should not be blocked")
	}
	if !IsBlocked(on, false, -2000) {
		t.Error("-2000 should be blocked")
	}
	if IsBlocked(on, true, -9999) {
		t.Error("exempt user should not be blocked")
	}
	if IsBlocked(&model.Settings{HardSpendingLimit: 2000}, false, -9999) {
		t.Error("disabled limit should not block")
	}
}

func TestCheckCustomAmountAndQuantity(t *testing.T) {
	s := &model.Settings{CustomTxMin: 100, CustomTxMax: 500, MaxItemQuantity: 5}
	for cents, wantErr := range map[int64]bool{0: true, -1: true, 99: true, 100: false, 500: false, 501: true} {
		if err := CheckCustomAmount(s, cents); (err != nil) != wantErr {
			t.Errorf("CheckCustomAmount(%d) = %v", cents, err)
		}
	}
	for q, wantErr := range map[int]bool{0: true, -2: true, 1: false, 5: false, 6: true} {
		if err := CheckQuantity(s, q); (err != nil) != wantErr {
			t.Errorf("CheckQuantity(%d) = %v", q, err)
		}
	}
}

func TestCheckKioskTarget(t *testing.T) {
	if err := CheckKioskTarget(&model.User{IsActive: true}); err != nil {
		t.Errorf("active member: %v", err)
	}
	if err := CheckKioskTarget(&model.User{IsActive: false}); err == nil {
		t.Error("inactive must be rejected")
	}
	if err := CheckKioskTarget(&model.User{IsActive: true, IsKiosk: true}); err == nil {
		t.Error("kiosk user must be rejected")
	}
}

func ptr[T any](v T) *T { return &v }

func TestCanCancel(t *testing.T) {
	now := time.Now()
	settings := &model.Settings{CancellationMinutes: 30}

	member := Actor{ID: 1}
	kiosk := Actor{ID: 9, IsKiosk: true}
	admin := Actor{ID: 2, IsAdmin: true}

	base := func() *model.Transaction {
		return &model.Transaction{
			ID: 100, UserID: ptr(int64(1)), CreatedByUserID: ptr(int64(1)),
			Type: "purchase", CreatedAt: now.Add(-5 * time.Minute),
		}
	}

	type tc struct {
		name   string
		actor  Actor
		mode   Mode
		mutate func(*model.Transaction)
		want   Kind // 0 = allowed
	}
	cases := []tc{
		// member
		{"member own", member, ModeMember, nil, 0},
		{"member other's txn", member, ModeMember, func(t *model.Transaction) { t.UserID = ptr(int64(5)) }, Forbidden},
		{"member txn created by admin", member, ModeMember, func(t *model.Transaction) { t.CreatedByUserID = ptr(int64(2)) }, Forbidden},
		{"member txn created by kiosk", member, ModeMember, func(t *model.Transaction) { t.CreatedByUserID = ptr(int64(9)) }, Forbidden},
		{"member anonymized", member, ModeMember, func(t *model.Transaction) { t.UserID = nil; t.AnonymizedAt = &now }, Forbidden},
		{"member already cancelled", member, ModeMember, func(t *model.Transaction) { t.CancelledAt = &now }, Invalid},
		{"member cancellation type", member, ModeMember, func(t *model.Transaction) { t.Type = "cancellation" }, Invalid},
		{"member window expired", member, ModeMember, func(t *model.Transaction) { t.CreatedAt = now.Add(-31 * time.Minute) }, Invalid},
		{"member window edge", member, ModeMember, func(t *model.Transaction) { t.CreatedAt = now.Add(-29 * time.Minute) }, 0},

		// kiosk
		{"kiosk own booking", kiosk, ModeKiosk, func(t *model.Transaction) { t.CreatedByUserID = ptr(int64(9)) }, 0},
		{"kiosk other creator", kiosk, ModeKiosk, nil, Forbidden},
		{"kiosk no creator", kiosk, ModeKiosk, func(t *model.Transaction) { t.CreatedByUserID = nil }, Forbidden},
		{"kiosk actor not kiosk", Actor{ID: 9}, ModeKiosk, func(t *model.Transaction) { t.CreatedByUserID = ptr(int64(9)) }, Forbidden},
		{"kiosk already cancelled", kiosk, ModeKiosk, func(t *model.Transaction) { t.CreatedByUserID = ptr(int64(9)); t.CancelledAt = &now }, Invalid},
		{"kiosk cancellation type", kiosk, ModeKiosk, func(t *model.Transaction) { t.CreatedByUserID = ptr(int64(9)); t.Type = "cancellation" }, Invalid},
		{"kiosk window expired", kiosk, ModeKiosk, func(t *model.Transaction) { t.CreatedByUserID = ptr(int64(9)); t.CreatedAt = now.Add(-time.Hour) }, Invalid},
		{"kiosk anonymized", kiosk, ModeKiosk, func(t *model.Transaction) { t.CreatedByUserID = ptr(int64(9)); t.UserID = nil }, Invalid},

		// admin
		{"admin any txn", admin, ModeAdmin, func(t *model.Transaction) { t.UserID = ptr(int64(7)); t.CreatedByUserID = ptr(int64(9)) }, 0},
		{"admin deposit", admin, ModeAdmin, func(t *model.Transaction) { t.Type = "deposit" }, 0},
		{"admin not admin", member, ModeAdmin, nil, Forbidden},
		{"admin already cancelled", admin, ModeAdmin, func(t *model.Transaction) { t.CancelledAt = &now }, Invalid},
		{"admin cancellation type", admin, ModeAdmin, func(t *model.Transaction) { t.Type = "cancellation" }, Invalid},
		{"admin window expired", admin, ModeAdmin, func(t *model.Transaction) { t.CreatedAt = now.Add(-2 * time.Hour) }, Invalid},
		{"admin anonymized", admin, ModeAdmin, func(t *model.Transaction) { t.UserID = nil; t.AnonymizedAt = &now }, Invalid},

		// unknown mode
		{"unknown mode", admin, Mode(0), nil, Forbidden},
	}
	for _, c := range cases {
		txn := base()
		if c.mutate != nil {
			c.mutate(txn)
		}
		err := CanCancel(c.actor, txn, settings, now, c.mode)
		if c.want == 0 {
			if err != nil {
				t.Errorf("%s: unexpected error %v", c.name, err)
			}
			continue
		}
		var le *Error
		if !errors.As(err, &le) {
			t.Errorf("%s: want ledger error kind %v, got %v", c.name, c.want, err)
			continue
		}
		if le.Kind != c.want {
			t.Errorf("%s: kind = %v (%q), want %v", c.name, le.Kind, le.Msg, c.want)
		}
	}
}

func TestNormalizeKey(t *testing.T) {
	if got := NormalizeKey("550E8400-E29B-41D4-A716-446655440000"); got != "550e8400-e29b-41d4-a716-446655440000" {
		t.Errorf("got %q", got)
	}
	for _, bad := range []string{"", "abc", "550e8400e29b41d4a716446655440000", "550e8400-e29b-41d4-a716-44665544000z", "'; DROP TABLE x;--"} {
		if got := NormalizeKey(bad); got != "" {
			t.Errorf("NormalizeKey(%q) = %q, want empty", bad, got)
		}
	}
}

func TestNewKey(t *testing.T) {
	a, b := NewKey(), NewKey()
	if NormalizeKey(a) != a || a == b {
		t.Errorf("bad keys %q %q", a, b)
	}
	if a[14] != '4' {
		t.Errorf("not a v4 uuid: %q", a)
	}
}
