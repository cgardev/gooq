---
title: Window Functions
description: Ranking, offset, and windowed aggregate functions with copy-on-write OverBuilder, typed FrameBounds, reusable WindowSpec, and named SELECT ... WINDOW clauses.
---

Window functions compute values across a window of rows related to the current
row without collapsing rows into a `GROUP BY`. In gooq, window functions return
`WindowField[T]`, and every aggregate (`Count`, `Sum`, `Avg`, `Min`, `Max`,
`StringAgg`, `ArrayAgg`) returns `AggregateField[T]` which can be windowed
directly via `.Over()`, `.OverWindow(spec)`, or `.OverName(name)`.

## The copy-on-write `OVER` builder and typed frames

`Over()` returns a copy-on-write `*OverBuilder[T]` supporting `PartitionBy`,
`OrderBy`, raw `Frame`, and typed frame clauses:

- `Rows(start)`, `Range(start)`, `Groups(start)`
- `RowsBetween(start, end)`, `RangeBetween(start, end)`, `GroupsBetween(start, end)`

Frame endpoints are constructed with `UnboundedPreceding()`, `Preceding(n)`,
`CurrentRow()`, `Following(n)`, and `UnboundedFollowing()` (negative offsets
record `gooq.ErrInvalidFrameBound`):

```go
runningTotal := gooq.Sum(db.Book.Price).
	FilterWhere(db.Book.InPrint.EQ(true)).
	Over().
	PartitionBy(db.Book.AuthorId).
	OrderBy(db.Book.PublishedAt.Asc()).
	RowsBetween(gooq.UnboundedPreceding(), gooq.CurrentRow()).
	End()
```

```sql
SUM("book"."price") FILTER (WHERE "book"."in_print" = $1)
OVER (
  PARTITION BY "book"."author_id"
  ORDER BY "book"."published_at" ASC
  ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW
)
```

## Reusable `WindowSpec` and named `SELECT ... WINDOW`

Define a reusable `WindowSpec` with `gooq.NewWindow()` and attach it inline with
`.OverWindow(spec)` or declare it once on the query with `.Window(name, spec)`
and reference it via `.OverName(name)`:

```go
byAuthor := gooq.NewWindow().
	PartitionBy(db.Book.AuthorId).
	OrderBy(db.Book.Price.Desc()).
	RowsBetween(gooq.UnboundedPreceding(), gooq.CurrentRow())

rows, err := gooq.Select3(
	db.Book.Title,
	gooq.RowNumber().OverName("w").As("rn"),
	gooq.Sum(db.Book.Price).OverName("w").As("running_total"),
).
	From(db.Book).
	Window("w", byAuthor).
	OrderBy(db.Book.AuthorId.Asc(), db.Book.Price.Desc()).
	Fetch(ctx, qdb)
```

```sql
SELECT "book"."title",
       ROW_NUMBER() OVER "w" AS "rn",
       SUM("book"."price") OVER "w" AS "running_total"
FROM "book"
WINDOW "w" AS (
  PARTITION BY "book"."author_id"
  ORDER BY "book"."price" DESC
  ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW
)
ORDER BY "book"."author_id" ASC, "book"."price" DESC
```

## Ranking, distribution, and offset functions

| Function | SQL | Returns |
| --- | --- | --- |
| `RowNumber()` | `ROW_NUMBER()` | `WindowField[int64]` |
| `Rank()` | `RANK()` | `WindowField[int64]` |
| `DenseRank()` | `DENSE_RANK()` | `WindowField[int64]` |
| `Ntile(buckets)` | `NTILE($1)` | `WindowField[int64]` |
| `PercentRank()` | `PERCENT_RANK()` | `WindowField[float64]` |
| `CumeDist()` | `CUME_DIST()` | `WindowField[float64]` |
| `Lead(f)` / `LeadWith(f, offset, def)` | `LEAD(f[, offset, def])` | `WindowField[T]` |
| `Lag(f)` / `LagWith(f, offset, def)` | `LAG(f[, offset, def])` | `WindowField[T]` |
| `FirstValue(f)` / `LastValue(f)` | `FIRST_VALUE(f)` / `LAST_VALUE(f)` | `WindowField[T]` |
| `NthValue(f, n)` | `NTH_VALUE(f, $1)` | `WindowField[T]` |
| `Sum(f).Over()` / `SumOver(f)` | `SUM(f) OVER (...)` | `Field[T]` |
| `Avg(f).Over()` / `AvgOver(f)` | `AVG(f) OVER (...)` | `Field[float64]` |
| `Count(f).Over()` / `CountOver(f)` | `COUNT(f) OVER (...)` | `Field[int64]` |

All of these work identically on both PostgreSQL and SQLite.
