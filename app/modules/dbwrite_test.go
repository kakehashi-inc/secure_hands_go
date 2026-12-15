package modules

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"secure_hands/app/models"
)

func TestReadStatement(t *testing.T) {
	for query, want := range map[string]bool{
		"SELECT 1":                                     true,
		"  select id FROM files":                       true,
		"-- note\nSELECT 1":                            true,
		"/* a */ /* b */ SELECT 1":                     true,
		"VALUES (1)":                                   true,
		"EXPLAIN QUERY PLAN SELECT 1":                  true,
		"WITH t(x) AS (SELECT 1) SELECT x FROM t":      true,
		"WITH t(x) AS (SELECT 1) DELETE FROM files":    false,
		"WITH t(x) AS (SELECT 1) insert INTO a SELECT": false,
		"INSERT INTO files VALUES (1)":                 false,
		"UPDATE files SET name = 'x'":                  false,
		"DELETE FROM sessions RETURNING id":            false,
		"PRAGMA wal_checkpoint(TRUNCATE)":              false,
		"VACUUM INTO 'x'":                              false,
		"":                                             false,
		"-- only a comment":                            false,
	} {
		if got := readStatement(query); got != want {
			t.Errorf("readStatement(%q) = %v, want %v", query, got, want)
		}
	}
}

// TestWriteGate checks that the writes of one pool take turns: a write
// transaction holds the gate until it ends, a write statement waits for
// it, a read does not, and a waiting writer gives up after the busy
// timeout with ErrWriteBusy or when its context ends.
func TestWriteGate(t *testing.T) {
	useDataDir(t)
	useMigrations(t, repoMigrations)
	db, err := OpenDB("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Exec(`CREATE TABLE gate_test (n INTEGER)`); err != nil {
		t.Fatal(err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM gate_test`).Scan(&n); err != nil {
		t.Errorf("a read during a write transaction = %v", err)
	}
	var wg sync.WaitGroup
	done := make(chan error, 1)
	wg.Go(func() {
		_, err := db.ExecContext(ctx, `INSERT INTO gate_test (n) VALUES (2)`)
		done <- err
	})
	select {
	case err := <-done:
		t.Fatalf("a write ran during a write transaction: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := tx.Exec(`INSERT INTO gate_test (n) VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if err := <-done; err != nil {
		t.Fatalf("the waiting write = %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM gate_test`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows after the two writes = %d, %v", n, err)
	}

	// A write with RETURNING outside a transaction holds the gate until
	// its rows are closed.
	rows, err := db.QueryContext(ctx, `INSERT INTO gate_test (n) VALUES (3) RETURNING n`)
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	_, err = db.ExecContext(waitCtx, `INSERT INTO gate_test (n) VALUES (4)`)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a write while rows of a write are open = %v, want the end of its context", err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}

	// A read-only transaction does not take the gate.
	ro, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO gate_test (n) VALUES (5)`); err != nil {
		t.Errorf("a write during a read-only transaction = %v", err)
	}
	_ = ro.Rollback()

	// A writer that waits longer than the busy timeout gives up.
	if testing.Short() {
		return
	}
	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = db.ExecContext(ctx, `INSERT INTO gate_test (n) VALUES (6)`)
	if !errors.Is(err, models.ErrWriteBusy) || !models.IsBusy(err) {
		t.Errorf("a write past the busy timeout = %v, want ErrWriteBusy", err)
	}
	if waited := time.Since(start); waited < busyTimeout {
		t.Errorf("the write gave up after %v, want %v", waited, busyTimeout)
	}
	_ = tx.Rollback()
	if _, err := db.ExecContext(ctx, `INSERT INTO gate_test (n) VALUES (7)`); err != nil {
		t.Errorf("a write after the rollback = %v", err)
	}
}
