---
title: Data Modification
description: INSERT, UPDATE, DELETE, PostgreSQL MERGE INTO (including PG 17+ BY SOURCE and RETURNING), TRUNCATE, EXPLAIN, BatchBind, and chunked BulkInsert.
---

gooq provides typed builders for `INSERT`, `UPDATE`, `DELETE`, `MERGE INTO`,
`TRUNCATE`, and `EXPLAIN`. Each builder ends in a terminal method that renders
SQL (`SQL`, `SQLFor`, `Using`) or executes the statement (`Execute`).
Statements with `Returning` or `Returning1..6` expose the full fluent fetch
surface documented in
[Fetching and mapping](/gooq/reference/fetching-and-mapping/).

## INSERT

Start with `InsertInto`, declare target columns with typed `Columns1` through
`Columns8` (or dynamic `Columns`), and supply one or more `Values` rows.
`Columns1..8` check each value's Go type at compile time and accept both
`Field[T]` and `NullField[T]`:

```go
result, err := gooq.InsertInto(db.Book).
	Columns3(db.Book.AuthorId, db.Book.Title, db.Book.Price).
	Values("a0000000-0000-0000-0000-000000000001", "Go in Action", 39.99).
	Execute(ctx, qdb)
```

```sql
INSERT INTO "book" ("author_id", "title", "price") VALUES ($1, $2, $3)
```

Multiple `Values` calls insert several rows in one statement:

```go
query := gooq.InsertInto(db.Book).
	Columns2(db.Book.AuthorId, db.Book.Title).
	Values("a0000000-0000-0000-0000-000000000001", "First").
	Values("a0000000-0000-0000-0000-000000000001", "Second")
```

Alternatively, build a row with `Set` assignments (`Set`, `SetField`, `SetNull`,
`SetDefault`, `SetSubquery`, and `SetValue` on nullable fields), insert defaults
with `DefaultValues`, or insert the result of a subquery with `Select`:

```go
query := gooq.InsertInto(db.Author).
	Set(db.Author.Name.Set("Ada Lovelace")).
	Set(db.Author.Email.Set("ada@example.com"))
```

An insert with no columns or rows returns `gooq.ErrEmptyInsert`; a row whose
value count differs from the column count returns `gooq.ErrColumnValueMismatch`.

## ON CONFLICT (upsert)

`OnConflict` names the conflict-target columns, with optional `.Where(cond)` for
partial unique indexes. On PostgreSQL, `OnConflictOnConstraint("constraint")`
targets a named constraint directly (`ErrConflictConstraintUnsupported` on
SQLite). Follow with `DoUpdateSet` (optionally chained with `.Set(...)` and
`.Where(cond)`) or `DoNothing`.

```go
query := gooq.InsertInto(db.Author).
	Columns2(db.Author.Name, db.Author.Email).
	Values("Ada Lovelace", "ada@example.com").
	OnConflict(db.Author.Email).
	DoUpdateSet(gooq.SetToExcluded(db.Author.Name)).
	Where(db.Author.Name.NE("Locked"))
```

```sql
INSERT INTO "author" ("name", "email") VALUES ($1, $2)
ON CONFLICT ("email") DO UPDATE SET "name" = EXCLUDED."name"
WHERE "author"."name" <> $3
```

`SetToExcluded` references the rejected row (`EXCLUDED.` on PostgreSQL,
`excluded.` on SQLite). `DoNothing` or `OnConflictDoNothing` silently skips
conflicting rows.

## RETURNING

`Returning` (dynamic `Record`) and `Returning1` through `Returning6` (typed
`Record1`..`Record6`, supporting both `Field[T]` and `NullField[T]`) append a
`RETURNING` clause on both PostgreSQL and SQLite:

```go
row, err := gooq.InsertInto(db.Book).
	Columns2(db.Book.AuthorId, db.Book.Title).
	Values("a0000000-0000-0000-0000-000000000001", "Go in Action").
	Returning2(db.Book.Id, db.Book.CreatedAt).
	FetchSingle(ctx, qdb)
```

```sql
INSERT INTO "book" ("author_id", "title") VALUES ($1, $2) RETURNING "id", "created_at"
```

## INSERT ... SELECT

`Select` inserts rows produced by a subquery. On `Columns1..8`, `Select`
enforces that the subquery's `RecordN` matches the declared column types at
compile time:

```go
source := gooq.Select2(db.Book.AuthorId, db.Book.Title).
	From(db.Book).
	Where(db.Book.Status.EQ(db.BookStatusOutOfPrint))

query := gooq.InsertInto(db.Book).
	Columns2(db.Book.AuthorId, db.Book.Title).
	Select(source)
```

## UPDATE

`Update` targets a table, `Set` applies assignments (including `SetField`,
`SetNull`, `SetDefault`, and `SetSubquery`), `From` adds secondary tables
(`UPDATE ... FROM`), `Where`/`And`/`Or` scopes the change, and `Returning` /
`Returning1..6` yields modified rows:

```go
updated, err := gooq.Update(db.Book).
	Set(db.Book.Price.SetField(db.Book.Price.Mul(1.1))).
	Set(db.Book.Status.Set(db.BookStatusInPrint)).
	Where(db.Book.PageCount.GE(int64(100))).
	Returning2(db.Book.Id, db.Book.Price).
	Fetch(ctx, qdb)
```

`SetDefault` emits `DEFAULT` on PostgreSQL and returns
`gooq.ErrDefaultExprUnsupported` on SQLite.

## DELETE

`DeleteFrom` targets a table, `UsingTable` adds a PostgreSQL `DELETE ... USING`
table, `Where`/`And`/`Or` scopes the deletion, and `Returning` / `Returning1..6`
yields deleted rows:

```go
deleted, err := gooq.DeleteFrom(db.Review).
	Where(db.Review.Rating.LT(int64(2))).
	Returning1(db.Review.Id).
	Fetch(ctx, qdb)
```

## Batch execution and chunked bulk inserts

gooq offers three batching helpers:

- `BatchExec(ctx, db, stmts...)` — executes heterogeneous statements in order,
  stopping on the first error.
- `BatchBind(ctx, db, templateStmt, argSets)` — prepares `templateStmt` once and
  executes it across every parameter slice in `argSets` (respecting `*gooq.DB`
  hooks and error translation).
- `BulkInsert[T](ctx, db, table, cols, items, rowFn, opts...)` — splits large
  slices into multi-row `INSERT` batches, automatically capping chunk sizes to
  the dialect's bind-parameter limit (65,535 on PostgreSQL, 32,766 on SQLite) or
  a caller-supplied `gooq.WithChunkSize(n)`:

```go
_, err := gooq.BulkInsert(
	ctx, qdb, db.Book,
	[]gooq.AnyField{db.Book.AuthorId, db.Book.Title, db.Book.Price},
	newBooks,
	func(b NewBook) []any { return []any{b.AuthorID, b.Title, b.Price} },
	gooq.WithChunkSize(500),
)
```

None of the batch helpers start a transaction automatically; wrap them in
`qdb.Tx` or `gooq.WithTx` when atomicity is required.

## MERGE INTO (PostgreSQL 15+ / 17+ / 18)

`MergeInto(target)` (or `With(cte).MergeInto(target)`) builds a PostgreSQL
`MERGE INTO` statement with `.UsingTable(source)` or `.UsingQuery(sub, alias)`
and `.On(cond)`, followed by any sequence of `WHEN` clauses:

- **Matched:** `WhenMatchedThenUpdate`, `WhenMatchedAndThenUpdate`,
  `WhenMatchedThenDelete`, `WhenMatchedAndThenDelete`, `WhenMatchedThenDoNothing`,
  `WhenMatchedAndThenDoNothing`.
- **Not matched (by target):** `WhenNotMatchedThenInsert`,
  `WhenNotMatchedAndThenInsert`, `WhenNotMatchedThenInsertValues`,
  `WhenNotMatchedAndThenInsertValues`, `WhenNotMatchedThenDoNothing`,
  `WhenNotMatchedAndThenDoNothing`.
- **Not matched by source (PostgreSQL 17+):**
  `WhenNotMatchedBySourceThenDelete`, `WhenNotMatchedBySourceAndThenDelete`,
  `WhenNotMatchedBySourceThenUpdate`, `WhenNotMatchedBySourceAndThenUpdate`,
  `WhenNotMatchedBySourceThenDoNothing`, `WhenNotMatchedBySourceAndThenDoNothing`.
- **`RETURNING` + `MergeAction()` (PostgreSQL 17+):** `Returning` and
  `Returning1..6` preserve table qualifiers to avoid ambiguity between target
  and source columns, and `gooq.MergeAction()` projects `merge_action()`
  (`"INSERT"`, `"UPDATE"`, or `"DELETE"`).

```go
results, err := gooq.With(incoming).
	MergeInto(db.Book).
	UsingTable(incoming).
	On(db.Book.Id.EQField(incoming.Field(db.Book.Id))).
	WhenMatchedThenUpdate(db.Book.Price.SetField(incoming.Field(db.Book.Price))).
	WhenNotMatchedThenInsert(
		db.Book.Id.SetField(incoming.Field(db.Book.Id)),
		db.Book.AuthorId.SetField(incoming.Field(db.Book.AuthorId)),
		db.Book.Title.SetField(incoming.Field(db.Book.Title)),
		db.Book.Price.SetField(incoming.Field(db.Book.Price)),
	).
	WhenNotMatchedBySourceThenDelete().
	Returning2(gooq.MergeAction(), db.Book.Id).
	Fetch(ctx, qdb)
```

Rendering `MERGE` for SQLite returns `gooq.ErrMergeUnsupported`; omitting all
`WHEN` clauses returns `gooq.ErrEmptyMerge`.

## TRUNCATE

`Truncate(table)` renders `TRUNCATE TABLE "table"` on PostgreSQL (with optional
`.RestartIdentity()`, `.ContinueIdentity()`, `.Cascade()`, `.Restrict()`) and
`DELETE FROM "table"` on SQLite (returning `gooq.ErrTruncateOptionUnsupported`
if PostgreSQL-only options are set):

```go
_, err := gooq.Truncate(db.Review).RestartIdentity().Cascade().Execute(ctx, qdb)
```

## EXPLAIN and EXPLAIN ANALYZE

`Explain(stmt)` and `ExplainAnalyze(stmt)` wrap any `Statement` in `EXPLAIN`
(PostgreSQL, with `.Analyze()`, `.Buffers()`, `.Costs(bool)`, and
`.Format(gooq.ExplainText | ExplainJSON | ExplainYAML | ExplainXML)`) or
`EXPLAIN QUERY PLAN` (SQLite). Call `.FetchPlan(ctx, qdb)` to retrieve the
plan lines portably across both dialects:

```go
lines, err := gooq.ExplainAnalyze(query).
	Buffers().
	Format(gooq.ExplainJSON).
	FetchPlan(ctx, qdb)
```
