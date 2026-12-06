package gooq

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"runtime"
	"testing"
)

func TestWithTxResultAndOpts(t *testing.T) {
	ctx := context.Background()

	t.Run("nil guards", func(t *testing.T) {
		if err := WithTxOpts(ctx, nil, nil, func(*sql.Tx) error { return nil }); !errors.Is(err, ErrNilDB) {
			t.Errorf("WithTxOpts(nil db) err = %v, want ErrNilDB", err)
		}
		db := openFakeDB()
		defer db.Close()
		if err := WithTxOpts(ctx, db, nil, nil); !errors.Is(err, ErrNilOperand) {
			t.Errorf("WithTxOpts(nil fn) err = %v, want ErrNilOperand", err)
		}
		if _, err := WithTxResult[int](ctx, db, nil); !errors.Is(err, ErrNilOperand) {
			t.Errorf("WithTxResult(nil fn) err = %v, want ErrNilOperand", err)
		}
	})

	t.Run("WithTxResult commits and returns typed value", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		got, err := WithTxResult(ctx, db, func(tx *sql.Tx) (int64, error) {
			return 42, nil
		})
		if err != nil || got != 42 {
			t.Fatalf("WithTxResult = (%d, %v), want (42, nil)", got, err)
		}
		if fakeTxCommitted != 1 || fakeTxRolled != 0 {
			t.Fatalf("committed=%d rolled=%d, want 1/0", fakeTxCommitted, fakeTxRolled)
		}
	})

	t.Run("WithTxResult rolls back and returns zero value on error", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		sentinel := errors.New("boom")
		got, err := WithTxResult(ctx, db, func(tx *sql.Tx) (int64, error) {
			return 99, sentinel
		})
		if !errors.Is(err, sentinel) || got != 0 {
			t.Fatalf("WithTxResult err = (%d, %v), want (0, boom)", got, err)
		}
		if fakeTxCommitted != 0 || fakeTxRolled != 1 {
			t.Fatalf("committed=%d rolled=%d, want 0/1", fakeTxCommitted, fakeTxRolled)
		}
	})
}

func TestDBTxAndNestedSavepoints(t *testing.T) {
	ctx := context.Background()

	t.Run("nested savepoints commit and rollback SQL", func(t *testing.T) {
		resetFake()
		rawDB := openFakeDB()
		defer rawDB.Close()

		var executed []string
		client := New(rawDB, Postgres(), WithHooks(ExecuteHookFuncs{
			AfterFunc: func(_ context.Context, ev ExecuteEvent) {
				executed = append(executed, ev.SQL)
			},
		}))

		val, err := client.TxResult(ctx, func(tx *DB) (string, error) {
			// Nested savepoint that rolls back cleanly.
			_ = tx.Tx(ctx, func(inner *DB) error {
				return errors.New("inner fail")
			})
			// Nested savepoint with non-nil opts rejected.
			if err := tx.TxOpts(ctx, &sql.TxOptions{ReadOnly: true}, func(*DB) error { return nil }); !errors.Is(err, ErrNestedTxOptions) {
				t.Errorf("nested TxOpts err = %v, want ErrNestedTxOptions", err)
			}
			// Nested savepoint that succeeds.
			return tx.TxResult(ctx, func(inner *DB) (string, error) {
				return "ok", nil
			})
		})
		if err != nil || val != "ok" {
			t.Fatalf("client.TxResult = (%q, %v), want (\"ok\", nil)", val, err)
		}
		want := []string{
			`SAVEPOINT "_gooq_sp_1"`,
			`ROLLBACK TO SAVEPOINT "_gooq_sp_1"`,
			`RELEASE SAVEPOINT "_gooq_sp_1"`,
			`SAVEPOINT "_gooq_sp_2"`,
			`RELEASE SAVEPOINT "_gooq_sp_2"`,
		}
		if !reflect.DeepEqual(executed, want) {
			t.Errorf("savepoint SQL = %#v, want %#v", executed, want)
		}
		if fakeTxCommitted != 1 || fakeTxRolled != 0 {
			t.Fatalf("committed=%d rolled=%d, want 1/0", fakeTxCommitted, fakeTxRolled)
		}
	})

	t.Run("nested savepoint rolls back on Goexit", func(t *testing.T) {
		resetFake()
		rawDB := openFakeDB()
		defer rawDB.Close()

		var executed []string
		client := New(rawDB, SQLite(), WithHooks(ExecuteHookFuncs{
			AfterFunc: func(_ context.Context, ev ExecuteEvent) {
				executed = append(executed, ev.SQL)
			},
		}))

		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = client.Tx(ctx, func(tx *DB) error {
				return tx.Tx(ctx, func(inner *DB) error {
					runtime.Goexit()
					return nil
				})
			})
		}()
		<-done

		want := []string{
			`SAVEPOINT "_gooq_sp_1"`,
			`ROLLBACK TO SAVEPOINT "_gooq_sp_1"`,
			`RELEASE SAVEPOINT "_gooq_sp_1"`,
		}
		if !reflect.DeepEqual(executed, want) {
			t.Errorf("Goexit savepoint SQL = %#v, want %#v", executed, want)
		}
		if fakeTxRolled != 1 {
			t.Errorf("outer tx rolled = %d, want 1", fakeTxRolled)
		}
	})

	t.Run("guards for nil *DB, nil fn, and non-beginner Querier", func(t *testing.T) {
		var nilDB *DB
		if err := nilDB.Tx(ctx, func(*DB) error { return nil }); !errors.Is(err, ErrNilDB) {
			t.Errorf("nilDB.Tx err = %v, want ErrNilDB", err)
		}
		client := New(failingQuerier{err: errors.New("x")}, Postgres())
		if err := client.Tx(ctx, nil); !errors.Is(err, ErrNilOperand) {
			t.Errorf("client.Tx(nil) err = %v, want ErrNilOperand", err)
		}
		if err := client.Tx(ctx, func(*DB) error { return nil }); !errors.Is(err, ErrTxUnsupported) {
			t.Errorf("non-beginner Tx err = %v, want ErrTxUnsupported", err)
		}
		if _, err := client.TxResult[int](ctx, nil); !errors.Is(err, ErrNilOperand) {
			t.Errorf("client.TxResult(nil) err = %v, want ErrNilOperand", err)
		}
	})

	t.Run("savepoint release failure rolls back, rollback failure skips release, concurrent sibling rejected", func(t *testing.T) {
		resetFake()
		rawDB := openFakeDB()
		defer rawDB.Close()

		var ops []string
		// 1. Concurrent sibling savepoint rejected with ErrConcurrentSavepoint.
		client := New(rawDB, SQLite(), WithHooks(ExecuteHookFuncs{
			AfterFunc: func(_ context.Context, ev ExecuteEvent) {
				ops = append(ops, ev.SQL)
			},
		}))
		err := client.Tx(ctx, func(tx *DB) error {
			started := make(chan struct{})
			release := make(chan struct{})
			doneA := make(chan error, 1)
			go func() {
				doneA <- tx.Tx(ctx, func(a *DB) error {
					close(started)
					<-release
					return nil
				})
			}()
			<-started
			errB := tx.Tx(ctx, func(b *DB) error { return nil })
			close(release)
			if errA := <-doneA; errA != nil {
				return errA
			}
			if !errors.Is(errB, ErrConcurrentSavepoint) {
				t.Errorf("concurrent sibling err = %v, want ErrConcurrentSavepoint", errB)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("concurrent test outer err: %v", err)
		}

		// 2. When ROLLBACK TO fails, RELEASE is NOT executed.
		ops = nil
		rbFailClient := New(rawDB, SQLite(), WithHooks(ExecuteHookFuncs{
			BeforeFunc: func(ctx context.Context, ev ExecuteEvent) context.Context {
				if ev.SQL == `ROLLBACK TO SAVEPOINT "_gooq_sp_1"` {
					c, cancel := context.WithCancel(ctx)
					cancel()
					return c
				}
				return ctx
			},
			AfterFunc: func(_ context.Context, ev ExecuteEvent) {
				ops = append(ops, ev.SQL)
			},
		}))
		_ = rbFailClient.Tx(ctx, func(tx *DB) error {
			return tx.Tx(ctx, func(sp *DB) error {
				return errors.New("inner fail")
			})
		})
		for _, op := range ops {
			if op == `RELEASE SAVEPOINT "_gooq_sp_1"` {
				t.Errorf("RELEASE executed after failed ROLLBACK TO: %v", ops)
			}
		}

		// 3. When RELEASE fails (canceled nested ctx), ROLLBACK TO runs via WithoutCancel.
		ops = nil
		relFailClient := New(rawDB, SQLite(), WithHooks(ExecuteHookFuncs{
			AfterFunc: func(_ context.Context, ev ExecuteEvent) {
				ops = append(ops, ev.SQL)
			},
		}))
		_ = relFailClient.Tx(ctx, func(tx *DB) error {
			nCtx, cancel := context.WithCancel(ctx)
			err := tx.Tx(nCtx, func(sp *DB) error {
				cancel()
				return nil
			})
			if !errors.Is(err, context.Canceled) {
				t.Errorf("canceled release err = %v, want context.Canceled", err)
			}
			return nil
		})
		foundRB := false
		for _, op := range ops {
			if op == `ROLLBACK TO SAVEPOINT "_gooq_sp_1"` {
				foundRB = true
			}
		}
		if !foundRB {
			t.Errorf("expected ROLLBACK TO after failed RELEASE, ops = %v", ops)
		}
	})
}
