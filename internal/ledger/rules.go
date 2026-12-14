package ledger

import (
	"fmt"
	"time"

	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/money"
)

// Upper bounds for amounts entered by admins and members, in cents.
const (
	MaxDepositCents int64 = 100_000_000 // 1.000.000 €
	MaxPriceCents   int64 = 1_000_000   // 10.000 €
	MaxLimitCents   int64 = 100_000_000 // 1.000.000 €
)

// Actor is the user performing an operation.
type Actor struct {
	ID      int64
	IsAdmin bool
	IsKiosk bool
}

// Mode selects the cancellation rule set.
type Mode int

const (
	ModeMember Mode = iota + 1
	ModeKiosk
	ModeAdmin
)

// UnitPrice returns the price tier applying to a user.
func UnitPrice(isBarteamer bool, item *model.Item) int64 {
	if isBarteamer {
		return item.PriceBarteamer
	}
	return item.PriceHelfer
}

// LimitApplies reports whether the hard spending limit applies to a user.
func LimitApplies(settings *model.Settings, exempt bool) bool {
	return settings.HardLimitEnabled && !exempt
}

// IsBlocked reports whether a user can no longer book any debit: the limit
// applies and the balance is at or below it.
func IsBlocked(settings *model.Settings, exempt bool, balance int64) bool {
	return LimitApplies(settings, exempt) && balance <= -settings.HardSpendingLimit
}

// CheckSpendingLimit rejects a booking of the signed amount (negative = debit)
// if the limit is enabled, the user is not exempt and the resulting balance
// would fall below -HardSpendingLimit. A booking may land exactly on the
// limit; users already past it are blocked for every further debit.
func CheckSpendingLimit(settings *model.Settings, exempt bool, balance, amount int64) error {
	return checkLimit(settings, exempt, balance, amount, "Bestellung")
}

func checkLimit(settings *model.Settings, exempt bool, balance, amount int64, subject string) error {
	if !LimitApplies(settings, exempt) || amount >= 0 {
		return nil
	}
	if balance+amount >= -settings.HardSpendingLimit {
		return nil
	}
	if balance <= -settings.HardSpendingLimit {
		return invalid(subject + " nicht möglich: Ausgabenlimit erreicht. Bitte erst einzahlen.")
	}
	return invalid(subject + " nicht möglich: Das Ausgabenlimit würde überschritten.")
}

// CheckCustomAmount validates a custom-transaction amount (positive cents)
// against the configured range.
func CheckCustomAmount(settings *model.Settings, cents int64) error {
	if cents <= 0 {
		return invalid("Ungültiger Betrag")
	}
	if cents < settings.CustomTxMin {
		return invalid(fmt.Sprintf("Mindestbetrag: %s", money.Format(settings.CustomTxMin)))
	}
	if cents > settings.CustomTxMax {
		return invalid(fmt.Sprintf("Maximalbetrag: %s", money.Format(settings.CustomTxMax)))
	}
	return nil
}

// CheckQuantity validates an order quantity.
func CheckQuantity(settings *model.Settings, quantity int) error {
	if quantity < 1 {
		return invalid("Ungültige Menge")
	}
	if quantity > settings.MaxItemQuantity {
		return invalid(fmt.Sprintf("Maximal %d Stück erlaubt", settings.MaxItemQuantity))
	}
	return nil
}

// CheckKioskTarget validates the user a kiosk books for: active, not a kiosk.
func CheckKioskTarget(target *model.User) error {
	if !target.IsActive {
		return invalid("Benutzer ist deaktiviert")
	}
	if target.IsKiosk {
		return invalid("Diese Aktion ist für Kiosk-Benutzer nicht verfügbar.")
	}
	return nil
}

// CanCancel decides whether actor may cancel txn at time now.
//
//   - member: the transaction belongs to the actor and was created by the actor
//   - kiosk:  the transaction was created by the actor (the kiosk user)
//   - admin:  any transaction
//
// In all modes the transaction must not be cancelled already, must not be a
// cancellation itself and must be inside the cancellation window; for kiosk and
// admin it must additionally not be anonymized.
func CanCancel(actor Actor, txn *model.Transaction, settings *model.Settings, now time.Time, mode Mode) error {
	switch mode {
	case ModeMember:
		if txn.UserID == nil || *txn.UserID != actor.ID {
			return forbidden("Zugriff verweigert")
		}
		if txn.CreatedByUserID == nil || *txn.CreatedByUserID != actor.ID {
			return forbidden("Diese Transaktion kann nur vom Ersteller storniert werden.")
		}
	case ModeKiosk:
		if !actor.IsKiosk || txn.CreatedByUserID == nil || *txn.CreatedByUserID != actor.ID {
			return forbidden("Zugriff verweigert")
		}
	case ModeAdmin:
		if !actor.IsAdmin {
			return forbidden("Zugriff verweigert")
		}
	default:
		return forbidden("Zugriff verweigert")
	}

	if txn.CancelledAt != nil {
		return invalid("Transaktion wurde bereits storniert")
	}
	if txn.Type == "cancellation" {
		return invalid("Stornobuchungen können nicht storniert werden")
	}
	if now.Sub(txn.CreatedAt) > time.Duration(settings.CancellationMinutes)*time.Minute {
		return invalid("Stornierungsfenster abgelaufen")
	}
	if txn.UserID == nil || txn.AnonymizedAt != nil {
		return invalid("Transaktion ist anonymisiert")
	}
	return nil
}
