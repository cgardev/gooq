package gooq

import (
	"context"
	"database/sql"
	"time"
)

type stmtPreparer interface {
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// BatchExec renders and executes each statement in order against the given
// Querier, returning the result of every executed statement. Each step is any
// value exposing an SQL method, which every Statement satisfies. Execution
// stops at the first error: the slice returned alongside a non-nil error holds
// the results of the steps that ran before the failure.
func BatchExec(ctx context.Context, db Querier, steps ...interface {
	SQL() (string, []any, error)
}) ([]sql.Result, error) {
	if isNilInterface(db) {
		return nil, ErrNilDB
	}
	results := make([]sql.Result, 0, len(steps))
	for _, step := range steps {
		if isNilInterface(step) {
			return results, ErrNilOperand
		}
		var query string
		var args []any
		var err error
		if qs, ok := step.(querierStatement); ok {
			query, args, err = qs.sqlForQuerier(db)
		} else {
			query, args, err = step.SQL()
		}
		if err != nil {
			return results, err
		}
		result, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			return results, err
		}
		results = append(results, result)
	}
	return results, nil
}

// BatchBind renders stmt once and executes it for each parameter slice in
// argSets. When db (or *DB's underlying Querier) supports PrepareContext, the
// statement is prepared once and reused across all argument sets while still
// firing *DB ExecuteHooks and error translation on every execution.
func BatchBind(ctx context.Context, db Querier, stmt Statement, argSets ...[]any) ([]sql.Result, error) {
	if isNilInterface(db) {
		return nil, ErrNilDB
	}
	if isNilNode(stmt) {
		return nil, ErrNilOperand
	}
	query, templateArgs, err := renderForQuerier(db, stmt)
	if err != nil {
		return nil, err
	}
	if len(argSets) == 0 {
		return nil, nil
	}
	if prepared, ok, err := prepareBatchStmt(ctx, db, query); err != nil {
		return nil, err
	} else if ok {
		return execPreparedBatch(ctx, db, query, prepared, len(templateArgs), argSets)
	}
	return execUnpreparedBatch(ctx, db, query, len(templateArgs), argSets)
}

func prepareBatchStmt(ctx context.Context, db Querier, query string) (*sql.Stmt, bool, error) {
	raw := db
	if wrapped, ok := db.(*DB); ok {
		raw = wrapped.querier
	}
	if isNilInterface(raw) {
		return nil, false, ErrNilDB
	}
	prep, ok := raw.(stmtPreparer)
	if !ok {
		return nil, false, nil
	}
	stmt, err := prep.PrepareContext(ctx, query)
	if err != nil {
		return nil, false, TranslateError(err)
	}
	return stmt, true, nil
}

func execPreparedBatch(ctx context.Context, db Querier, query string, prepared *sql.Stmt, expectedArgs int, argSets [][]any) ([]sql.Result, error) {
	defer prepared.Close()
	wrapped, _ := db.(*DB)
	results := make([]sql.Result, 0, len(argSets))
	for _, args := range argSets {
		if len(args) != expectedArgs {
			return results, ErrColumnValueMismatch
		}
		res, err := execPreparedOne(ctx, wrapped, query, prepared, args)
		if err != nil {
			return results, err
		}
		results = append(results, res)
	}
	if err := prepared.Close(); err != nil {
		return results, TranslateError(err)
	}
	return results, nil
}

func execPreparedOne(ctx context.Context, wrapped *DB, query string, prepared *sql.Stmt, args []any) (sql.Result, error) {
	if wrapped == nil {
		res, err := prepared.ExecContext(ctx, args...)
		return res, TranslateError(err)
	}
	ev := ExecuteEvent{
		SQL:     query,
		Args:    append([]any(nil), args...),
		Dialect: wrapped.Dialect(),
		IsQuery: false,
	}
	ctx = wrapped.runBefore(ctx, ev)
	start := time.Now()
	res, err := prepared.ExecContext(ctx, args...)
	ev.Duration = time.Since(start)
	ev.Err = TranslateError(err)
	wrapped.runAfter(ctx, ev)
	return res, ev.Err
}

func execUnpreparedBatch(ctx context.Context, db Querier, query string, expectedArgs int, argSets [][]any) ([]sql.Result, error) {
	results := make([]sql.Result, 0, len(argSets))
	for _, args := range argSets {
		if len(args) != expectedArgs {
			return results, ErrColumnValueMismatch
		}
		res, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			return results, TranslateError(err)
		}
		results = append(results, res)
	}
	return results, nil
}

type bulkInsertConfig struct {
	chunkSize    int
	hasChunkSize bool
}

// BulkInsertOption configures BulkInsert behavior.
type BulkInsertOption func(*bulkInsertConfig)

// WithChunkSize sets the maximum number of rows inserted per multi-row INSERT
// statement. Values above the dialect's maximum bind-parameter limit are capped
// automatically so no statement exceeds protocol limits.
func WithChunkSize(n int) BulkInsertOption {
	return func(cfg *bulkInsertConfig) {
		cfg.chunkSize = n
		cfg.hasChunkSize = true
	}
}

func validateBulkInsertArgs[T any](db Querier, tbl Table, cols []AnyField, rowFn func(T) []any, opts []BulkInsertOption) (int, error) {
	if isNilInterface(db) {
		return 0, ErrNilDB
	}
	if isNilTable(tbl) {
		return 0, ErrNilTable
	}
	if len(cols) == 0 {
		return 0, ErrEmptyInsert
	}
	for _, c := range cols {
		if isNilNode(c) {
			return 0, ErrNilOperand
		}
	}
	if rowFn == nil {
		return 0, ErrNilOperand
	}
	var cfg bulkInsertConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.hasChunkSize && cfg.chunkSize <= 0 {
		return 0, ErrInvalidChunkSize
	}
	dialect, _ := resolveDialectAndMapping(db, Postgres(), false)
	maxRows := max(1, dialect.maxBindParams()/len(cols))
	chunkSize := min(1000, maxRows)
	if cfg.hasChunkSize {
		chunkSize = min(cfg.chunkSize, maxRows)
	}
	return chunkSize, nil
}

// BulkInsert inserts items into tbl in chunked multi-row INSERT statements,
// returning the total rows affected across all chunks. Chunks are bounded both
// by WithChunkSize (default 1000) and by the active dialect's parameter limit.
func BulkInsert[T any](
	ctx context.Context,
	db Querier,
	tbl Table,
	cols []AnyField,
	items []T,
	rowFn func(T) []any,
	opts ...BulkInsertOption,
) (int64, error) {
	chunkSize, err := validateBulkInsertArgs(db, tbl, cols, rowFn, opts)
	if err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, nil
	}

	var total int64
	for start := 0; start < len(items); start += chunkSize {
		end := min(start+chunkSize, len(items))
		ins := InsertInto(tbl).Columns(cols...)
		for _, item := range items[start:end] {
			row := rowFn(item)
			if len(row) != len(cols) {
				return total, ErrColumnValueMismatch
			}
			ins = ins.Values(row...)
		}
		res, err := ins.Execute(ctx, db)
		if err != nil {
			return total, err
		}
		if res != nil {
			n, err := res.RowsAffected()
			if err != nil {
				return total, err
			}
			total += n
		}
	}
	return total, nil
}
