package ledger

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
)

// Service runs the booking operations. Every operation is a single database
// transaction that locks the affected user row and re-checks eligibility
// inside the transaction.
type Service struct {
	Store *store.Store
}

// New returns a ledger Service.
func New(st *store.Store) *Service { return &Service{Store: st} }

// Hook runs inside the booking transaction after a successful (non-replayed)
// booking, e.g. to write an audit event atomically with the change.
type Hook func(ctx context.Context, tx pgx.Tx, txn *model.Transaction) error

// Booking is the outcome of a booking operation.
type Booking struct {
	Transaction *model.Transaction
	// Target is the user the booking was made against (locked row state).
	Target *model.User
	// NewBalance is the target's balance after the booking.
	NewBalance int64
	// Replayed is true if the idempotency key had been used before; nothing
	// was booked and Transaction is the original booking.
	Replayed bool
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// NormalizeKey returns the canonical (lower-case) form of a UUID idempotency
// key, or "" if s is not a valid UUID. An empty key disables idempotency.
func NormalizeKey(s string) string {
	s = strings.TrimSpace(s)
	if !uuidRe.MatchString(s) {
		return ""
	}
	return strings.ToLower(s)
}

// OrderInput describes a purchase.
type OrderInput struct {
	Actor        Actor
	TargetUserID int64
	ItemID       int64
	Quantity     int
	// Kiosk applies the kiosk target rules (active, not a kiosk user).
	Kiosk bool
	// Key is an optional idempotency key (UUID).
	Key  string
	Hook Hook
}

// PlaceOrder books a purchase of Quantity items against the target's tab.
func (s *Service) PlaceOrder(ctx context.Context, in OrderInput) (*Booking, error) {
	var out *Booking
	err := s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		target, err := lockTarget(ctx, tx, in.TargetUserID)
		if err != nil {
			return err
		}
		prior, replay, err := claim(ctx, tx, in.Actor.ID, in.Key)
		if err != nil {
			return err
		}
		if replay {
			out, err = replayed(ctx, tx, target, prior)
			return err
		}

		settings, err := store.GetSettings(ctx, tx)
		if err != nil {
			return fmt.Errorf("get settings: %w", err)
		}
		if in.Kiosk {
			if err := CheckKioskTarget(target); err != nil {
				return err
			}
		}
		if err := CheckQuantity(settings, in.Quantity); err != nil {
			return err
		}

		item, err := store.GetItem(ctx, tx, in.ItemID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return notFound("Artikel nicht gefunden")
			}
			return fmt.Errorf("get item: %w", err)
		}
		if item.DeletedAt != nil {
			return notFound("Artikel nicht gefunden")
		}

		balance, err := store.GetUserBalanceForUpdate(ctx, tx, target.ID)
		if err != nil {
			return fmt.Errorf("get balance: %w", err)
		}

		unitPrice := UnitPrice(target.IsBarteamer, item)
		amount := -(unitPrice * int64(in.Quantity))
		if err := checkLimit(settings, target.SpendingLimitDisabled, balance, amount, "Bestellung"); err != nil {
			return err
		}

		title := item.Name
		qty := in.Quantity
		createdBy := in.Actor.ID
		targetID := target.ID
		txn, err := store.CreateTransaction(ctx, tx, &model.Transaction{
			UserID:          &targetID,
			Amount:          amount,
			ItemTitle:       &title,
			UnitPrice:       &unitPrice,
			Quantity:        &qty,
			Type:            "purchase",
			CreatedByUserID: &createdBy,
		})
		if err != nil {
			return err
		}
		if err := finish(ctx, tx, in.Actor.ID, in.Key, txn, in.Hook); err != nil {
			return err
		}
		out = &Booking{Transaction: txn, Target: target, NewBalance: balance + amount}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CustomInput describes a member's own free-text debit booking.
type CustomInput struct {
	Actor       Actor // also the target
	Description string
	// Cents is the positive amount to debit.
	Cents int64
	Key   string
	Hook  Hook
}

// CreateCustom books a custom debit transaction against the actor's own tab.
func (s *Service) CreateCustom(ctx context.Context, in CustomInput) (*Booking, error) {
	var out *Booking
	err := s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		target, err := lockTarget(ctx, tx, in.Actor.ID)
		if err != nil {
			return err
		}
		prior, replay, err := claim(ctx, tx, in.Actor.ID, in.Key)
		if err != nil {
			return err
		}
		if replay {
			out, err = replayed(ctx, tx, target, prior)
			return err
		}

		settings, err := store.GetSettings(ctx, tx)
		if err != nil {
			return fmt.Errorf("get settings: %w", err)
		}
		if err := CheckCustomAmount(settings, in.Cents); err != nil {
			return err
		}
		balance, err := store.GetUserBalanceForUpdate(ctx, tx, target.ID)
		if err != nil {
			return fmt.Errorf("get balance: %w", err)
		}
		if err := checkLimit(settings, target.SpendingLimitDisabled, balance, -in.Cents, "Buchung"); err != nil {
			return err
		}

		desc := in.Description
		createdBy := in.Actor.ID
		targetID := target.ID
		txn, err := store.CreateTransaction(ctx, tx, &model.Transaction{
			UserID:          &targetID,
			Amount:          -in.Cents,
			Description:     &desc,
			Type:            "custom",
			CreatedByUserID: &createdBy,
		})
		if err != nil {
			return err
		}
		if err := finish(ctx, tx, in.Actor.ID, in.Key, txn, in.Hook); err != nil {
			return err
		}
		out = &Booking{Transaction: txn, Target: target, NewBalance: balance - in.Cents}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DepositInput describes an admin deposit.
type DepositInput struct {
	Actor        Actor
	TargetUserID int64
	Cents        int64
	Note         string
	Key          string
	Hook         Hook
}

// Deposit books a credit against the target's tab. Kiosk accounts cannot
// receive deposits.
func (s *Service) Deposit(ctx context.Context, in DepositInput) (*Booking, error) {
	var out *Booking
	err := s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		target, err := lockTarget(ctx, tx, in.TargetUserID)
		if err != nil {
			return err
		}
		prior, replay, err := claim(ctx, tx, in.Actor.ID, in.Key)
		if err != nil {
			return err
		}
		if replay {
			out, err = replayed(ctx, tx, target, prior)
			return err
		}

		if target.IsKiosk {
			return forbidden("Diese Aktion ist für Kiosk-Benutzer nicht verfügbar.")
		}
		if in.Cents <= 0 || in.Cents > MaxDepositCents {
			return invalid("Ungültiger Betrag")
		}
		balance, err := store.GetUserBalanceForUpdate(ctx, tx, target.ID)
		if err != nil {
			return fmt.Errorf("get balance: %w", err)
		}

		note := in.Note
		createdBy := in.Actor.ID
		targetID := target.ID
		txn, err := store.CreateTransaction(ctx, tx, &model.Transaction{
			UserID:          &targetID,
			Amount:          in.Cents,
			Description:     &note,
			Type:            "deposit",
			CreatedByUserID: &createdBy,
		})
		if err != nil {
			return err
		}
		if err := finish(ctx, tx, in.Actor.ID, in.Key, txn, in.Hook); err != nil {
			return err
		}
		out = &Booking{Transaction: txn, Target: target, NewBalance: balance + in.Cents}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CancelInput describes a cancellation.
type CancelInput struct {
	Actor Actor
	TxnID int64
	Mode  Mode
	Hook  Hook
}

// Cancel voids a transaction by booking its counter-transaction. The original
// is locked and eligibility is re-checked inside the transaction; a concurrent
// cancellation yields a Conflict error. The returned transaction is the
// original, as it was before cancellation.
func (s *Service) Cancel(ctx context.Context, in CancelInput) (*model.Transaction, error) {
	var orig *model.Transaction
	err := s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		txn, err := store.GetTransactionForUpdate(ctx, tx, in.TxnID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return notFound("Transaktion nicht gefunden")
			}
			return fmt.Errorf("get transaction: %w", err)
		}
		// Serialize with concurrent bookings of the same user.
		if txn.UserID != nil {
			if _, err := store.LockUser(ctx, tx, *txn.UserID); err != nil && !errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("lock user: %w", err)
			}
		}
		settings, err := store.GetSettings(ctx, tx)
		if err != nil {
			return fmt.Errorf("get settings: %w", err)
		}
		if err := CanCancel(in.Actor, txn, settings, time.Now(), in.Mode); err != nil {
			var le *Error
			if errors.As(err, &le) && txn.CancelledAt != nil && le.Kind == Invalid {
				return conflict(le.Msg)
			}
			return err
		}

		if err := store.CancelTransaction(ctx, tx, txn.ID, in.Actor.ID); err != nil {
			switch {
			case errors.Is(err, store.ErrNotFound):
				return conflict("Transaktion wurde bereits storniert")
			case errors.Is(err, store.ErrAnonymized):
				return invalid("Transaktion ist anonymisiert")
			}
			return fmt.Errorf("cancel transaction: %w", err)
		}
		if in.Hook != nil {
			if err := in.Hook(ctx, tx, txn); err != nil {
				return err
			}
		}
		orig = txn
		return nil
	})
	if err != nil {
		return nil, err
	}
	return orig, nil
}

func lockTarget(ctx context.Context, tx pgx.Tx, id int64) (*model.User, error) {
	u, err := store.LockUser(ctx, tx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, notFound("Benutzer nicht gefunden")
		}
		return nil, fmt.Errorf("lock user: %w", err)
	}
	return u, nil
}

// claim registers the idempotency key if present. replay is true if the key
// was used before, in which case prior is the original transaction ID.
func claim(ctx context.Context, tx pgx.Tx, actorID int64, key string) (prior int64, replay bool, err error) {
	if key == "" {
		return 0, false, nil
	}
	claimed, prior, err := store.ClaimIdempotencyKey(ctx, tx, actorID, key)
	if err != nil {
		return 0, false, err
	}
	return prior, !claimed, nil
}

func replayed(ctx context.Context, tx pgx.Tx, target *model.User, txnID int64) (*Booking, error) {
	txn, err := store.GetTransaction(ctx, tx, txnID)
	if err != nil {
		return nil, fmt.Errorf("load replayed transaction: %w", err)
	}
	balance, err := store.GetUserBalance(ctx, tx, target.ID)
	if err != nil {
		return nil, fmt.Errorf("get balance: %w", err)
	}
	return &Booking{Transaction: txn, Target: target, NewBalance: balance, Replayed: true}, nil
}

func finish(ctx context.Context, tx pgx.Tx, actorID int64, key string, txn *model.Transaction, hook Hook) error {
	if key != "" {
		if err := store.SetIdempotencyTransaction(ctx, tx, actorID, key, txn.ID); err != nil {
			return err
		}
	}
	if hook != nil {
		return hook(ctx, tx, txn)
	}
	return nil
}

// NewKey returns a fresh random (version 4) UUID for use as idempotency key.
func NewKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on supported platforms; without a key the
		// form simply books without idempotency.
		return ""
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
