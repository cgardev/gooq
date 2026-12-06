package gooq

import (
	"context"
	"database/sql"
	"errors"
)

// WithTx runs fn inside a database transaction. The transaction is started with
// BeginTx and is committed when fn returns a nil error. When fn returns an
// error the transaction is rolled back and the returned error joins fn's error
// with any rollback error. When fn panics the transaction is rolled back and
// the panic is re-raised after the rollback completes.
//
// The *sql.Tx passed to fn satisfies Querier, so every statement builder can be
// executed against it and participates in the same transaction.
func WithTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	// Track completion explicitly so abnormal exits (panic, panic(nil), or
	// runtime.Goexit from t.Fatal/t.Skip) always roll back and release the
	// pooled connection.
	done := false
	defer func() {
		if !done {
			_ = tx.Rollback()
		}
	}()

	if err = fn(tx); err != nil {
		done = true
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return errors.Join(err, rollbackErr)
		}
		return err
	}

	done = true
	return tx.Commit()
}
