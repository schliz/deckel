package ledger

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/schliz/deckel/internal/pin"
	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

func TestVerifyKioskPinLockout(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := New(store.New(pool))

	noPin := testdb.CreateUser(t, pool, "pin-none")
	if err := svc.VerifyKioskPin(ctx, noPin, ""); err != nil {
		t.Fatalf("user without PIN must pass: %v", err)
	}

	u := testdb.CreateUser(t, pool, "pin-user")
	hash, err := pin.Hash("4711")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetKioskPinHash(ctx, pool, u, &hash); err != nil {
		t.Fatal(err)
	}
	now := time.Now()

	asInvalid := func(err error) *Error {
		t.Helper()
		var le *Error
		if !errors.As(err, &le) || le.Kind != Invalid {
			t.Fatalf("want invalid ledger error, got %v", err)
		}
		return le
	}

	// Four wrong attempts, then a right one resets the counter.
	for i := 0; i < 4; i++ {
		asInvalid(svc.verifyKioskPin(ctx, u, "0000", now))
	}
	if err := svc.verifyKioskPin(ctx, u, "4711", now); err != nil {
		t.Fatalf("correct PIN: %v", err)
	}
	st, _ := store.LockKioskPin(ctx, pool, u)
	if st.FailedAttempts != 0 || st.LockedUntil != nil {
		t.Fatalf("counter not reset: %+v", st)
	}

	// Five wrong attempts lock; even the right PIN is refused during the lock.
	for i := 0; i < 5; i++ {
		asInvalid(svc.verifyKioskPin(ctx, u, "1111", now))
	}
	le := asInvalid(svc.verifyKioskPin(ctx, u, "4711", now.Add(time.Minute)))
	if le.Msg == "" || le.Msg[:4] != "PIN-" {
		t.Errorf("lock message = %q", le.Msg)
	}
	// After the lock expires the right PIN works again and clears the lock.
	if err := svc.verifyKioskPin(ctx, u, "4711", now.Add(PinLockout+time.Second)); err != nil {
		t.Fatalf("after lockout: %v", err)
	}
	st, _ = store.LockKioskPin(ctx, pool, u)
	if st.LockedUntil != nil || st.FailedAttempts != 0 {
		t.Fatalf("lock not cleared: %+v", st)
	}

	// Removing the PIN lifts the requirement.
	if err := store.SetKioskPinHash(ctx, pool, u, nil); err != nil {
		t.Fatal(err)
	}
	if err := svc.VerifyKioskPin(ctx, u, ""); err != nil {
		t.Fatalf("after removal: %v", err)
	}

	if err := svc.VerifyKioskPin(ctx, -1, "1234"); err == nil {
		t.Error("unknown user must fail")
	}
}
