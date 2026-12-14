package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/service/anonymize"
	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

// bruteBalance recomputes a user's balance straight from the transactions table.
func bruteBalance(t *testing.T, db store.DBTX, userID int64) int64 {
	t.Helper()
	var b int64
	err := db.QueryRow(context.Background(), `
		SELECT u.balance_carryover + COALESCE((SELECT SUM(amount) FROM transactions WHERE user_id = u.id), 0)
		FROM users u WHERE u.id = $1`, userID).Scan(&b)
	if err != nil {
		t.Fatalf("brute balance: %v", err)
	}
	return b
}

func TestTxBalanceTriggerInsertUpdateDelete(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := testdb.CreateUser(t, pool, "trg-a")
	b := testdb.CreateUser(t, pool, "trg-b")

	check := func(step string) {
		t.Helper()
		for _, id := range []int64{a, b} {
			got, err := store.GetUserBalance(ctx, pool, id)
			if err != nil {
				t.Fatal(err)
			}
			if want := bruteBalance(t, pool, id); got != want {
				t.Fatalf("%s: user %d balance = %d, brute force = %d", step, id, got, want)
			}
		}
	}

	tx1 := testdb.CreateTransaction(t, pool, a, 1000, "deposit", time.Time{})
	tx2 := testdb.CreateTransaction(t, pool, a, -250, "purchase", time.Time{})
	check("insert")
	if got, _ := store.GetUserBalance(ctx, pool, a); got != 750 {
		t.Fatalf("balance = %d, want 750", got)
	}

	if _, err := pool.Exec(ctx, `UPDATE transactions SET amount = -400 WHERE id = $1`, tx2); err != nil {
		t.Fatal(err)
	}
	check("update amount")

	if _, err := pool.Exec(ctx, `UPDATE transactions SET user_id = $2 WHERE id = $1`, tx2, b); err != nil {
		t.Fatal(err)
	}
	check("move to other user")
	if got, _ := store.GetUserBalance(ctx, pool, b); got != -400 {
		t.Fatalf("user b balance = %d, want -400", got)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM transactions WHERE id = $1`, tx1); err != nil {
		t.Fatal(err)
	}
	check("delete")

	// Cancel through the store: counter booking nets the balance to zero.
	tx3 := testdb.CreateTransaction(t, pool, a, -100, "purchase", time.Time{})
	before, _ := store.GetUserBalance(ctx, pool, a)
	if err := store.CancelTransaction(ctx, pool, tx3, a); err != nil {
		t.Fatal(err)
	}
	after, _ := store.GetUserBalance(ctx, pool, a)
	if after != before+100 {
		t.Fatalf("after cancel balance = %d, want %d", after, before+100)
	}
	check("cancel")
}

func TestBalanceStableAcrossAnonymization(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	uid := testdb.CreateUser(t, pool, "anon")
	old := time.Now().AddDate(0, -40, 0)
	testdb.CreateTransaction(t, pool, uid, 1000, "deposit", old)
	testdb.CreateTransaction(t, pool, uid, -300, "purchase", old)
	testdb.CreateTransaction(t, pool, uid, -200, "purchase", time.Time{})

	before, err := store.GetUserBalance(ctx, pool, uid)
	if err != nil {
		t.Fatal(err)
	}
	if before != 500 {
		t.Fatalf("balance before = %d, want 500", before)
	}

	res, err := anonymize.Run(ctx, store.New(pool), 36, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ran {
		t.Fatal("anonymization did not run")
	}

	after, err := store.GetUserBalance(ctx, pool, uid)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("balance changed across anonymization: %d -> %d", before, after)
	}
	u, err := store.GetUserWithBalance(ctx, pool, uid)
	if err != nil {
		t.Fatal(err)
	}
	if u.BalanceCarryover != 700 || u.Balance != 500 {
		t.Fatalf("carryover=%d balance=%d, want 700 / 500", u.BalanceCarryover, u.Balance)
	}
	if got := bruteBalance(t, pool, uid); got != 500 {
		t.Fatalf("brute force balance = %d, want 500", got)
	}
}

// TestAggregatesMatchBruteForce compares the stored-balance based queries with
// a direct SUM, inside one repeatable-read snapshot so concurrent test
// binaries cannot skew the comparison.
func TestAggregatesMatchBruteForce(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	ids := make([]int64, 4)
	for i := range ids {
		ids[i] = testdb.CreateUser(t, pool, "agg")
		testdb.CreateTransaction(t, pool, ids[i], int64(i-2)*500, "deposit", time.Time{})
	}

	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		SELECT u.id, u.is_active AND NOT u.is_kiosk,
		       u.balance_carryover + COALESCE((SELECT SUM(amount) FROM transactions WHERE user_id = u.id), 0)
		FROM users u`)
	if err != nil {
		t.Fatal(err)
	}
	type bf struct {
		active  bool
		balance int64
	}
	brute := map[int64]bf{}
	var sumAll, sumNeg int64
	var activeCount int
	for rows.Next() {
		var id int64
		var e bf
		if err := rows.Scan(&id, &e.active, &e.balance); err != nil {
			t.Fatal(err)
		}
		brute[id] = e
		if e.active {
			activeCount++
			sumAll += e.balance
			if e.balance < 0 {
				sumNeg += e.balance
			}
		}
	}
	rows.Close()
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}

	if got, _ := store.GetAllBalancesSum(ctx, tx); got != sumAll {
		t.Errorf("GetAllBalancesSum = %d, want %d", got, sumAll)
	}
	if got, _ := store.GetNegativeBalancesSum(ctx, tx); got != sumNeg {
		t.Errorf("GetNegativeBalancesSum = %d, want %d", got, sumNeg)
	}

	for _, id := range ids {
		wantRank := 1
		for oid, o := range brute {
			if oid != id && o.active && o.balance > brute[id].balance {
				wantRank++
			}
		}
		rank, total, err := store.GetUserRank(ctx, tx, id)
		if err != nil {
			t.Fatal(err)
		}
		if rank != wantRank || total != activeCount {
			t.Errorf("GetUserRank(%d) = %d/%d, want %d/%d", id, rank, total, wantRank, activeCount)
		}
		if got, _ := store.GetUserBalance(ctx, tx, id); got != brute[id].balance {
			t.Errorf("GetUserBalance(%d) = %d, want %d", id, got, brute[id].balance)
		}
	}

	// Whole-table invariant: every user's stored balance equals the brute force one.
	list, err := store.ListActiveUsersWithBalance(ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != activeCount {
		t.Errorf("ListActiveUsersWithBalance returned %d users, want %d", len(list), activeCount)
	}
	for _, u := range list {
		if u.Balance != brute[u.ID].balance {
			t.Errorf("user %d list balance %d, want %d", u.ID, u.Balance, brute[u.ID].balance)
		}
	}
	all, total, err := store.ListUsersWithBalance(ctx, tx, 1000000, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != len(brute) || len(all) != len(brute) {
		t.Errorf("ListUsersWithBalance total=%d len=%d, want %d", total, len(all), len(brute))
	}
	for i, u := range all {
		if u.Balance != brute[u.ID].balance {
			t.Errorf("user %d balance %d, want %d", u.ID, u.Balance, brute[u.ID].balance)
		}
		if i > 0 && all[i-1].Balance > u.Balance {
			t.Errorf("ListUsersWithBalance not sorted ascending at %d", i)
		}
	}
}

func TestGetUserBalanceForUpdate(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	uid := testdb.CreateUser(t, pool, "lock")
	testdb.CreateTransaction(t, pool, uid, 300, "deposit", time.Time{})

	st := store.New(pool)
	err := st.WithTx(ctx, func(tx pgx.Tx) error {
		got, err := store.GetUserBalanceForUpdate(ctx, tx, uid)
		if err != nil {
			return err
		}
		if got != 300 {
			t.Errorf("balance = %d, want 300", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetUserBalanceForUpdate(ctx, pool, -1); err == nil {
		t.Error("expected error for missing user")
	}
}
