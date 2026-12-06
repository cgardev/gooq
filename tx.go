package gooq

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
)

type txBeginner interface {
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// WithTx runs fn inside a database transaction using default transaction
// options. It commits on a nil error and rolls back on error, panic, or
// runtime.Goexit.
func WithTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	return WithTxOpts(ctx, db, nil, fn)
}

// WithTxOpts runs fn inside a database transaction configured with opts.
func WithTxOpts(ctx context.Context, db *sql.DB, opts *sql.TxOptions, fn func(tx *sql.Tx) error) error {
	if db == nil {
		return ErrNilDB
	}
	if fn == nil {
		return ErrNilOperand
	}
	tx, err := db.BeginTx(ctx, opts)
	if err != nil {
		return TranslateError(err)
	}
	return runSQLTx(tx, func() error { return fn(tx) })
}

// WithTxResult runs fn inside a database transaction and returns its typed
// result on commit.
func WithTxResult[T any](ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) (T, error)) (T, error) {
	return WithTxResultOpts(ctx, db, nil, fn)
}

// WithTxResultOpts runs fn inside a database transaction configured with opts
// and returns its typed result on commit.
func WithTxResultOpts[T any](ctx context.Context, db *sql.DB, opts *sql.TxOptions, fn func(tx *sql.Tx) (T, error)) (T, error) {
	var zero T
	if fn == nil {
		return zero, ErrNilOperand
	}
	var out T
	err := WithTxOpts(ctx, db, opts, func(tx *sql.Tx) error {
		v, err := fn(tx)
		if err != nil {
			return err
		}
		out = v
		return nil
	})
	if err != nil {
		return zero, err
	}
	return out, nil
}

func runSQLTx(tx *sql.Tx, fn func() error) error {
	// Track completion explicitly so panic, panic(nil), and runtime.Goexit
	// always roll back and release the pooled connection.
	done := false
	defer func() {
		if !done {
			_ = tx.Rollback()
		}
	}()

	if err := fn(); err != nil {
		done = true
		if rbErr := tx.Rollback(); rbErr != nil {
			return errors.Join(err, rbErr)
		}
		return err
	}

	done = true
	return TranslateError(tx.Commit())
}

// Tx runs fn inside a transaction on *DB. When called on a *DB that is already
// inside a transaction (or constructed over a *sql.Tx), Tx transparently uses a
// SQL SAVEPOINT so nested calls compose safely on both PostgreSQL and SQLite.
func (db *DB) Tx(ctx context.Context, fn func(tx *DB) error) error {
	return db.TxOpts(ctx, nil, fn)
}

// TxOpts runs fn inside a transaction on *DB with the supplied sql.TxOptions.
// Passing non-nil opts to a nested savepoint transaction returns
// ErrNestedTxOptions.
func (db *DB) TxOpts(ctx context.Context, opts *sql.TxOptions, fn func(tx *DB) error) error {
	if db == nil || isNilInterface(db.querier) {
		return ErrNilDB
	}
	if fn == nil {
		return ErrNilOperand
	}
	if db.inTx() {
		return db.runSavepoint(ctx, opts, fn)
	}
	beginner, ok := db.querier.(txBeginner)
	if !ok {
		return ErrTxUnsupported
	}
	sqlTx, err := beginner.BeginTx(ctx, opts)
	if err != nil {
		return TranslateError(err)
	}
	child := db.clone()
	child.querier = sqlTx
	child.txDepth = 1
	child.spCounter = &atomic.Uint64{}
	child.childActive = &atomic.Bool{}
	return runSQLTx(sqlTx, func() error { return fn(child) })
}

// TxResult runs fn inside a transaction (or nested SAVEPOINT) on *DB and
// returns its typed result on commit/release.
func (db *DB) TxResult[T any](ctx context.Context, fn func(tx *DB) (T, error)) (T, error) {
	return db.TxResultOpts(ctx, nil, fn)
}

// TxResultOpts runs fn inside a transaction with opts on *DB and returns its
// typed result on commit/release.
func (db *DB) TxResultOpts[T any](ctx context.Context, opts *sql.TxOptions, fn func(tx *DB) (T, error)) (T, error) {
	var zero T
	if fn == nil {
		return zero, ErrNilOperand
	}
	var out T
	err := db.TxOpts(ctx, opts, func(tx *DB) error {
		v, err := fn(tx)
		if err != nil {
			return err
		}
		out = v
		return nil
	})
	if err != nil {
		return zero, err
	}
	return out, nil
}

func (db *DB) inTx() bool {
	if db.txDepth > 0 {
		return true
	}
	_, isSQLTx := db.querier.(*sql.Tx)
	return isSQLTx
}

func renderSavepointCommand(d Dialect, verb, name string) (string, error) {
	b := newBuilder(d)
	b.writeString(verb)
	b.writeString(" ")
	b.writeIdentifier(name)
	q, _, err := b.result()
	return q, err
}

func (db *DB) execSavepoint(ctx context.Context, verb, name string) error {
	query, err := renderSavepointCommand(db.Dialect(), verb, name)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, query)
	return err
}

func (db *DB) rollbackSavepoint(ctx context.Context, name string) error {
	if rbErr := db.execSavepoint(ctx, "ROLLBACK TO SAVEPOINT", name); rbErr != nil {
		// Never release the savepoint when rollback failed; releasing would
		// merge un-rolled-back writes into the enclosing transaction.
		return rbErr
	}
	return db.execSavepoint(ctx, "RELEASE SAVEPOINT", name)
}

func (db *DB) runSavepoint(ctx context.Context, opts *sql.TxOptions, fn func(tx *DB) error) error {
	if opts != nil {
		return ErrNestedTxOptions
	}
	if db.childActive != nil && !db.childActive.CompareAndSwap(false, true) {
		return ErrConcurrentSavepoint
	}
	if db.childActive != nil {
		defer db.childActive.Store(false)
	}
	counter := db.spCounter
	if counter == nil {
		counter = &atomic.Uint64{}
	}
	spName := fmt.Sprintf("_gooq_sp_%d", counter.Add(1))
	if err := db.execSavepoint(ctx, "SAVEPOINT", spName); err != nil {
		return err
	}

	child := db.clone()
	child.txDepth = db.txDepth + 1
	child.spCounter = counter
	child.childActive = &atomic.Bool{}

	released := false
	defer func() {
		if !released {
			_ = db.rollbackSavepoint(context.WithoutCancel(ctx), spName)
		}
	}()

	if err := fn(child); err != nil {
		released = true
		if rbErr := db.rollbackSavepoint(context.WithoutCancel(ctx), spName); rbErr != nil {
			return errors.Join(err, rbErr)
		}
		return err
	}

	if err := db.execSavepoint(ctx, "RELEASE SAVEPOINT", spName); err != nil {
		released = true
		if rbErr := db.rollbackSavepoint(context.WithoutCancel(ctx), spName); rbErr != nil {
			return errors.Join(err, rbErr)
		}
		return err
	}
	released = true
	return nil
}
