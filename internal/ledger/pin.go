package ledger

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/pin"
	"github.com/schliz/deckel/internal/store"
)

// Kiosk PIN lockout policy.
const (
	PinMaxAttempts = 5
	PinLockout     = 5 * time.Minute
)

// VerifyKioskPin checks the optional kiosk PIN of a target user before a
// kiosk booking. Users without a PIN always pass. A wrong PIN increments the
// failed-attempt counter; the PinMaxAttempts-th failure locks PIN entry for
// PinLockout. A correct PIN resets the counter. The attempt state is
// committed even when verification fails.
func (s *Service) VerifyKioskPin(ctx context.Context, userID int64, given string) error {
	return s.verifyKioskPin(ctx, userID, given, time.Now())
}

func (s *Service) verifyKioskPin(ctx context.Context, userID int64, given string, now time.Time) error {
	var verr error
	err := s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		st, err := store.LockKioskPin(ctx, tx, userID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return notFound("Benutzer nicht gefunden")
			}
			return err
		}
		if st.Hash == nil {
			return nil
		}
		if st.LockedUntil != nil && now.Before(*st.LockedUntil) {
			verr = invalid(fmt.Sprintf("PIN-Eingabe gesperrt. Bitte in %s erneut versuchen.", remaining(st.LockedUntil.Sub(now))))
			return nil
		}
		if pin.Verify(*st.Hash, given) {
			if st.FailedAttempts != 0 || st.LockedUntil != nil {
				return store.SetKioskPinAttempts(ctx, tx, userID, 0, nil)
			}
			return nil
		}
		failed := st.FailedAttempts + 1
		if st.LockedUntil != nil {
			// A previous lock has expired: start a fresh series.
			failed = 1
		}
		if failed >= PinMaxAttempts {
			until := now.Add(PinLockout)
			if err := store.SetKioskPinAttempts(ctx, tx, userID, 0, &until); err != nil {
				return err
			}
			verr = invalid(fmt.Sprintf("Falsche PIN. PIN-Eingabe für %s gesperrt.", remaining(PinLockout)))
			return nil
		}
		if err := store.SetKioskPinAttempts(ctx, tx, userID, failed, nil); err != nil {
			return err
		}
		left := PinMaxAttempts - failed
		verr = invalid(fmt.Sprintf("Falsche PIN. Noch %d %s.", left, pluralAttempts(left)))
		return nil
	})
	if err != nil {
		return err
	}
	return verr
}

func pluralAttempts(n int) string {
	if n == 1 {
		return "Versuch"
	}
	return "Versuche"
}

func remaining(d time.Duration) string {
	if d <= time.Minute {
		return "1 Minute"
	}
	return fmt.Sprintf("%d Minuten", int((d+time.Minute-1)/time.Minute))
}
