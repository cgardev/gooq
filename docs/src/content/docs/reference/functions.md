---
title: Functions, Aggregates, CASE and CAST
description: Scalar functions, AggregateField with FILTER and OVER, StringAgg, WithinGroup, searched and simple CASE, and dialect-aware CAST.
---

gooq exposes SQL functions as typed free functions returning covariant refined
fields, `AggregateField[T]`, or `Expr[T]`, so results compose directly in
projections, `WHERE`, `HAVING`, and `ORDER BY`.

## Scalar functions

```go
gooq.Upper(db.Author.Name)   // StringField: UPPER("author"."name")
gooq.Lower(db.Author.Email)  // StringField: LOWER("author"."email")
gooq.Trim(db.Author.Name)    // StringField: TRIM("author"."name")
gooq.Length(db.Book.Title)   // NumericField[int64]: LENGTH("book"."title")
gooq.Abs(db.Book.Price)      // NumericField[float64]: ABS("book"."price")
gooq.Round(db.Book.Price)    // NumericField[float64]: ROUND("book"."price")
```

For any SQL function not covered by a dedicated helper, `Function[T](name, args...)`
builds a typed call.

## Aggregates, `FilterWhere`, `StringAgg`, and `WithinGroup`

`Count`, `CountStar`, `CountDistinct`, `Sum`, `Avg`, `Min`, `Max`, and
`ArrayAgg` all return `AggregateField[T]`, which implements `Field[T]` and adds:

- `.FilterWhere(cond)` — emits `FILTER (WHERE ...)` (supported on both
  PostgreSQL and SQLite; chained calls combine with `AND`).
- `.Over()`, `.OverWindow(spec)`, `.OverName(name)` — turns any aggregate (even
  filtered ones) into a window expression.

```go
query := gooq.Select3(
	db.Book.AuthorId,
	gooq.CountStar(),
	gooq.Count(db.Book.Id).FilterWhere(db.Book.Price.GE(30.0)),
).
	From(db.Book).
	GroupBy(db.Book.AuthorId)
```

`StringAgg(field, delim)` renders `STRING_AGG` on both PostgreSQL and SQLite
(3.44+) and supports `.Distinct()`, `.OrderBy(...)`, and `.FilterWhere(...)`:

```go
titles := gooq.StringAgg(db.Book.Title, ", ").
	OrderBy(db.Book.Title.Asc()).
	FilterWhere(db.Book.InPrint.EQ(true))
```

For PostgreSQL ordered-set aggregates (such as `PERCENTILE_CONT`), use
`WithinGroup[T](fnName, args, orders...)`. Rendering on SQLite returns
`gooq.ErrWithinGroupUnsupported`:

```go
median := gooq.WithinGroup[float64](
	"PERCENTILE_CONT",
	[]gooq.AnyField{gooq.Val(0.5)},
	db.Book.Price.Asc(),
)
```

## Null-handling helpers

```go
gooq.Coalesce(db.Book.Subtitle, db.Book.Title)
gooq.NullIf(db.Book.PageCount, int64(0))
gooq.Greatest(db.Book.Price, 10.0) // GREATEST on PG, scalar MAX on SQLite
gooq.Least(db.Book.Price, 50.0)    // LEAST on PG, scalar MIN on SQLite
```

## CASE expressions (`Case` and `CaseValue`)

Use `Case[T]()` for searched `CASE WHEN <cond> THEN <val> ... END`, or
`CaseValue[K, T](subject)` for simple `CASE <subject> WHEN <key> THEN <val> ... END`:

```go
// Searched CASE
band := gooq.Case[string]().
	When(db.Book.Price.LT(10.0), "budget").
	When(db.Book.Price.LT(30.0), "standard").
	Else("premium").
	End()

// Simple CASE
label := gooq.CaseValue[db.BookStatus, string](db.Book.Status).
	When(db.BookStatusInPrint, "available").
	When(db.BookStatusDraft, "draft").
	Else("archived").
	End()
```

Both builders are copy-on-write and also support `WhenField` and `ElseField`.

## CAST and `CastType`

Use `Cast[T](field, sqlType)` (or `ExprOf(field).Cast[T](sqlType)`) for an
explicit SQL type string, or `CastType(field, sqlType)` with a dialect-aware
`SQLType[T]` descriptor (such as `gooq.SQLInt8`, `gooq.SQLText`, `gooq.SQLFloat8`,
`gooq.SQLUUID`) so PostgreSQL and SQLite automatically receive their native type
names:

```go
wholePrice := gooq.CastType(db.Book.Price, gooq.SQLInt8)
// PostgreSQL: CAST("book"."price" AS BIGINT)
// SQLite:     CAST("book"."price" AS INTEGER)
```
