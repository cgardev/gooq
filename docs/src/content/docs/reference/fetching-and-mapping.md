---
title: Fetching and Mapping
description: Terminal fetch methods, Go 1.27 fluent struct mapping, *gooq.DB client, hooks, error translation, and nested SAVEPOINT transactions.
---

Once a query is built it must be turned into SQL or executed. This page covers
the terminal methods, fluent struct mapping, the `*gooq.DB` client wrapper,
error translation, and transaction helpers.

## The Querier interface and `*gooq.DB`

Fetch and execute methods accept a `gooq.Querier`, which is satisfied by
`*sql.DB`, `*sql.Tx`, and `*gooq.DB`. Wrap a `*sql.DB` (or `*sql.Tx`) in
`gooq.NewDB` to configure a default dialect, execution hooks, and schema/table
remapping once instead of repeating `.Using(dialect)` on every statement:

```go
qdb := gooq.NewDB(conn, gooq.Postgres()).
	WithMapping(gooq.RenderMapping{
		Schemas: map[string]string{"public": "tenant_42"},
	}).
	WithHooks(gooq.ExecuteHookFuncs{
		BeforeFunc: func(ctx context.Context, ev *gooq.ExecuteEvent) context.Context {
			log.Printf("SQL: %s args=%v", ev.SQL, ev.Args)
			return ctx
		},
		AfterFunc: func(ctx context.Context, ev *gooq.ExecuteEvent) {
			if ev.Err != nil {
				log.Printf("SQL error (%s): %v", ev.Duration, ev.Err)
			}
		},
	})
```

An explicit `.Using(d)` on a statement always takes precedence over the dialect
configured on `*gooq.DB`. Multiple hooks execute `Before` in FIFO order and
`After` in LIFO order.

## Rendering SQL

`SQL` renders for the bound (or default PostgreSQL) dialect; `SQLFor` renders
for an explicit dialect. Both return `(string, []any, error)`. For logging and
debugging, `SQLInlined(stmt)` and `SQLInlinedFor(stmt, d)` render the statement
with every bind argument safely formatted as a SQL literal.

```go
sqlText, args, err := gooq.Select1(db.Book.Id).
	From(db.Book).
	Where(db.Book.InPrint.EQ(true)).
	SQLFor(gooq.Postgres())

debugSQL, err := gooq.SQLInlinedFor(
	gooq.Select1(db.Book.Id).From(db.Book).Where(db.Book.Price.GT(20.0)),
	gooq.Postgres(),
)
```

## Fetching rows directly

Every `SELECT` step exposes these execution terminals returning positional
`RecordN` rows (or dynamic `Record` rows from `gooq.Select`):

- `Fetch(ctx, db)` — returns all rows (`[]R`).
- `FetchOne(ctx, db)` — returns the single row, zero value when empty, or
  `gooq.ErrTooManyRows` when more than one row matches.
- `FetchSingle(ctx, db)` — requires exactly one row; returns `sql.ErrNoRows`
  when empty and `gooq.ErrTooManyRows` when more than one matches.
- `FetchOptional(ctx, db)` — returns `(row, found, error)` (`found == false` on
  zero rows, `ErrTooManyRows` on >1).
- `FetchAny(ctx, db)` — returns the first row and `true` (or zero and `false`
  when empty) without erroring when more rows exist.
- `FetchSeq(ctx, db)` — streams rows lazily as `iter.Seq2[R, error]`.
- `FetchExists(ctx, db)` — returns `bool` (`SELECT EXISTS(...)`).
- `FetchCount(ctx, db)` — returns `int64` (`SELECT COUNT(*) FROM (...)`).
- `FetchAs[U](ctx, db, mapFn)` — maps every row `R` into `U` via `mapFn`.

`Record1` through `Record22` also expose `.Unpack()` for multi-value
destructuring, and dynamic `Record` exposes Go 1.27 typed accessors
`rec.Field(col)`, `rec.Value[T]("name")`, and `rec.ValueAt[T](0)`:

```go
rows, err := gooq.Select2(db.Book.Id, db.Book.Title).
	From(db.Book).
	Where(db.Book.InPrint.EQ(true)).
	Fetch(ctx, qdb)

for _, row := range rows {
	id, title := row.Unpack()
	_ = id
	_ = title
}
```

## Fluent struct mapping (Go 1.27)

Every `SELECT` and `RETURNING` step embeds Go 1.27 generic terminal methods that
map rows directly into Go structs by matching `db` struct tags (falling back to
case-insensitive Go field names):

- `.FetchInto[S](ctx, db)` — `([]S, error)`
- `.FetchOneInto[S](ctx, db)` — `(S, error)`
- `.FetchSingleInto[S](ctx, db)` — `(S, error)`
- `.FetchOptionalInto[S](ctx, db)` — `(S, bool, error)`
- `.FetchAnyInto[S](ctx, db)` — `(S, bool, error)`
- `.FetchSeqInto[S](ctx, db)` — `iter.Seq2[S, error]`
- `.FetchMap[K, S](ctx, db, keyColumn)` — `(map[K]S, error)`
- `.FetchMapBy[S, K](ctx, db, keyFn)` — `(map[K]S, error)`
- `.FetchGroups[K, S](ctx, db, keyColumn)` — `(map[K][]S, error)`
- `.FetchGroupsBy[S, K](ctx, db, keyFn)` — `(map[K][]S, error)`

```go
type BookRow struct {
	ID       string           `db:"id"`
	Title    string           `db:"title"`
	Subtitle sql.Null[string] `db:"subtitle"`
	Price    float64          `db:"price"`
}

books, err := gooq.Select4(db.Book.Id, db.Book.Title, db.Book.Subtitle, db.Book.Price).
	From(db.Book).
	FetchInto[BookRow](ctx, qdb)

byID, err := gooq.Select2(db.Book.Id, db.Book.Title).
	From(db.Book).
	FetchMapBy(ctx, qdb, func(b BookRow) string { return b.ID })

for book, err := range gooq.Select2(db.Book.Id, db.Book.Title).
	From(db.Book).
	FetchSeqInto[BookRow](ctx, qdb) {
	if err != nil {
		return err
	}
	_ = book
}
```

The package-level helpers `gooq.FetchInto`, `gooq.FetchOneInto`,
`gooq.FetchMap`, `gooq.FetchGroups`, `gooq.ReturningInto`, and
`gooq.ReturningOneInto` remain available for callers that prefer free functions.

## Mapping RETURNING rows

`Returning` and typed `Returning1` through `Returning6` return a
`ReturningStep[R]` exposing the exact same fluent fetch surface (`Fetch`,
`FetchSingle`, `FetchOptional`, `FetchAny`, `FetchSeq`, `FetchInto[S]`,
`FetchSingleInto[S]`, `FetchMap`, `FetchGroups`, `FetchAs`, and `Execute`):

```go
inserted, err := gooq.InsertInto(db.Book).
	Columns2(db.Book.AuthorId, db.Book.Title).
	Values("a0000000-0000-0000-0000-000000000001", "Go in Action").
	Returning2(db.Book.Id, db.Book.CreatedAt).
	FetchSingle(ctx, qdb)
```

## Error translation

Execution methods automatically wrap PostgreSQL SQLSTATE codes and SQLite
extended error codes with portable sentinel errors via `gooq.TranslateError`:

- `gooq.ErrUniqueViolation` (PG `23505`, SQLite `2067` / `1555` / `2579`)
- `gooq.ErrForeignKeyViolation` (PG `23503`, SQLite `787`)
- `gooq.ErrNotNullViolation` (PG `23502`, SQLite `1299`)
- `gooq.ErrCheckViolation` (PG `23514`, SQLite `275`)
- `gooq.ErrSerializationFailure` (PG `40001`, SQLite `BUSY` / `LOCKED`)
- `gooq.ErrDeadlock` (PG `40P01`)

Inspect them with `errors.Is(err, gooq.ErrUniqueViolation)` without importing
any database driver package.

## Transactions and nested SAVEPOINTs

`WithTx`, `WithTxOpts`, `WithTxResult[T]`, and `WithTxResultOpts[T]` run a
callback inside a transaction on `*sql.DB`, committing on `nil` error and
rolling back on error, panic, or `runtime.Goexit`:

```go
authorID, err := gooq.WithTxResult(ctx, conn, func(tx *sql.Tx) (string, error) {
	row, err := gooq.InsertInto(db.Author).
		Columns2(db.Author.Name, db.Author.Email).
		Values("Ada Lovelace", "ada@example.com").
		Returning1(db.Author.Id).
		FetchSingle(ctx, tx)
	return row.V1, err
})
```

On `*gooq.DB`, call `qdb.Tx`, `qdb.TxOpts`, `qdb.TxResult[T]`, or
`qdb.TxResultOpts[T]`. Nested calls automatically manage monotonic SQL
`SAVEPOINT`s (`SAVEPOINT`, `RELEASE SAVEPOINT`, `ROLLBACK TO SAVEPOINT`), so an
inner rollback does not abort the enclosing transaction:

```go
err := qdb.Tx(ctx, func(tx *gooq.DB) error {
	// Outer work...
	_ = tx.Tx(ctx, func(sp *gooq.DB) error {
		// Rolled back to savepoint on error without aborting tx.
		return errRecoverable
	})
	return nil
})
```
