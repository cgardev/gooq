---
title: SELECT Statements
description: Building SELECT queries with gooq, including joins, grouping, ordering, pagination, and row locking.
---

A `SELECT` statement starts from one of the `Select1` through `Select22` free
functions. The number in the name is the number of projected columns, and the
returned builder is typed by those columns so that each fetched row carries the
correct Go types.

## Projection

```go
query := gooq.Select2(db.Book.Id, db.Book.Title).
    From(db.Book)
```

```sql
SELECT "book"."id", "book"."title" FROM "book"
```

Use `Star` to project an unqualified `*`. It takes no arguments and is
type-erased, so it serves as a projection column or as an argument to a function:

```go
query := gooq.Select1(gooq.Star()).
    From(db.Book)
```

```sql
SELECT * FROM "book"
```

Columns may be aliased with `As`:

```go
query := gooq.Select1(db.Book.Title.As("book_title")).
    From(db.Book)
```

```sql
SELECT "book"."title" AS "book_title" FROM "book"
```

## FROM and joins

`From` sets the primary table (a generated table, `CTE`, or `DerivedTable`).
gooq supports the full SQL join family:

- `Join` / `InnerJoin`, `LeftJoin`, `RightJoin`, `FullJoin` — followed by
  `On(cond)`, `Using(cols...)`, or `OnKey(fk)` (synthesizing the join predicate
  directly from generated `ForeignKeyMeta`).
- `CrossJoin(table)` — Cartesian product (`CROSS JOIN`), taking no `ON` clause.
- `LeftSemiJoin(table).On(cond)` and `LeftAntiJoin(table).On(cond)` —
  jOOQ-style ergonomic semi- and anti-joins that desugar cleanly to portable
  `EXISTS` / `NOT EXISTS` predicates without duplicating outer rows.
- `CrossJoinLateral(derived)`, `InnerJoinLateral(derived).On(cond)`, and
  `LeftJoinLateral(derived).On(cond)` — PostgreSQL `LATERAL` joins against
  correlated derived tables (`gooq.ErrLateralUnsupported` on SQLite).

```go
query := gooq.Select2(db.Book.Title, db.Author.Name).
    From(db.Book).
    InnerJoin(db.Author).OnKey(db.Book.ForeignKeys()[0])
```

```sql
SELECT "book"."title", "author"."name"
FROM "book"
INNER JOIN "author" ON "book"."author_id" = "author"."id"
```

```go
// Authors with at least one book (desugars to WHERE EXISTS (...)):
activeAuthors := gooq.Select2(db.Author.Id, db.Author.Name).
    From(db.Author).
    LeftSemiJoin(db.Book).On(db.Book.AuthorId.EQField(db.Author.Id))

// PostgreSQL LATERAL join for the highest-priced book per author:
topBook := gooq.Select2(db.Book.Title, db.Book.Price).
    From(db.Book).
    Where(db.Book.AuthorId.EQField(db.Author.Id)).
    OrderBy(db.Book.Price.Desc()).
    Limit(1).
    AsTable("top_book")

query := gooq.Select3(db.Author.Name, topBook.Field(db.Book.Title), topBook.Field(db.Book.Price)).
    From(db.Author).
    InnerJoinLateral(topBook).On(gooq.True())
```

A `LeftJoin` or `FullJoin` may leave columns null. Wrap non-nullable columns
with `gooq.Nullable(col)` or map into pointer / `sql.Null[T]` struct fields to
capture absent rows safely.

## WHERE

`Where` takes a condition. Chain `And` and `Or` on the builder to extend it.

```go
query := gooq.Select1(db.Book.Id).
    From(db.Book).
    Where(db.Book.InPrint.EQ(true)).
    And(db.Book.PageCount.GT(int64(100)))
```

```sql
SELECT "book"."id" FROM "book"
WHERE "book"."in_print" = $1 AND "book"."page_count" > $2
```

To build nested boolean logic, combine conditions with the free functions `And`,
`Or`, and `Not` before passing them to `Where`. See
[Expressions](/gooq/reference/expressions/) for details.

## DISTINCT and DISTINCT ON

`Distinct` removes duplicate rows from the result. On PostgreSQL, `DistinctOn`
keeps the first row per distinct expression tuple (`gooq.ErrDistinctOnUnsupported`
on SQLite):

```go
// Highest-priced book per author on PostgreSQL:
query := gooq.Select2(db.Book.AuthorId, db.Book.Title).
    DistinctOn(db.Book.AuthorId).
    From(db.Book).
    OrderBy(db.Book.AuthorId.Asc(), db.Book.Price.Desc())
```

```sql
SELECT DISTINCT ON ("book"."author_id") "book"."author_id", "book"."title"
FROM "book"
ORDER BY "book"."author_id" ASC, "book"."price" DESC
```

## GROUP BY and HAVING

`GroupBy` takes one or more grouping fields. `Having` filters the grouped rows
and accepts the same conditions as `Where`, typically over an aggregate.

```go
query := gooq.Select2(db.Book.AuthorId, gooq.Count(db.Book.Id)).
    From(db.Book).
    GroupBy(db.Book.AuthorId).
    Having(gooq.Count(db.Book.Id).GT(int64(3)))
```

```sql
SELECT "book"."author_id", COUNT("book"."id")
FROM "book"
GROUP BY "book"."author_id"
HAVING COUNT("book"."id") > $1
```

## ORDER BY

`OrderBy` accepts order expressions produced by `Asc` and `Desc` on any field.

```go
query := gooq.Select2(db.Book.Title, db.Book.Price).
    From(db.Book).
    OrderBy(db.Book.Price.Desc(), db.Book.Title.Asc())
```

```sql
SELECT "book"."title", "book"."price"
FROM "book"
ORDER BY "book"."price" DESC, "book"."title" ASC
```

### NULLS FIRST and NULLS LAST

Order expressions expose `NullsFirst` and `NullsLast` to control where null
values appear.

```go
query := gooq.Select2(db.Book.Title, db.Book.PublishedAt).
    From(db.Book).
    OrderBy(db.Book.PublishedAt.Desc().NullsLast())
```

```sql
SELECT "book"."title", "book"."published_at"
FROM "book"
ORDER BY "book"."published_at" DESC NULLS LAST
```

## LIMIT, OFFSET, keyset pagination (`Seek`), and `WITH TIES`

`Limit` and `Offset` accept `int64` inline literals. When you want bind
parameters (for prepared-statement plan reuse) or expression bounds, use
`LimitParam`, `OffsetParam`, or `LimitField`:

```go
query := gooq.Select2(db.Book.Id, db.Book.Title).
    From(db.Book).
    OrderBy(db.Book.CreatedAt.Desc()).
    LimitParam(20).
    OffsetParam(40)
```

### Keyset pagination (`OrderBy1..4` + `Seek` / `SeekBefore`)

For deep pagination without `OFFSET` drift, use typed `OrderBy1` through
`OrderBy4` with `gooq.Asc(field)` / `gooq.Desc(field)`, followed by `Seek(...)`
or `SeekBefore(...)` with the cursor values from the last fetched row:

```go
page, err := gooq.Select2(db.Book.Price, db.Book.Id).
    From(db.Book).
    OrderBy2(gooq.Desc(db.Book.Price), gooq.Asc(db.Book.Id)).
    Seek(lastPrice, lastID).
    LimitParam(20).
    Fetch(ctx, qdb)
```

- When every ordering term shares the same direction (all `ASC` or all `DESC`),
  `Seek` emits a compact SQL row-value tuple comparison such as
  `("book"."price", "book"."id") > ($1, $2)`.
- When directions are mixed (for example `price DESC, id ASC`), `Seek` expands
  the exact lexicographic disjunctive predicate automatically.

### Row-value tuples (`Row2..4`)

Construct standalone typed SQL row-value tuples with `Row2`, `Row3`, or `Row4`
for `EQ`, `NE`, `GT`, `GE`, `LT`, `LE`, `*Row` tuple comparisons, and `In` /
`NotIn`:

```go
cursor := gooq.Row2(db.Book.Price, db.Book.Id)
query := gooq.Select1(db.Book.Title).
    From(db.Book).
    Where(cursor.GT(29.50, lastID))
```

### `FETCH FIRST ... WITH TIES`

On PostgreSQL, append `.WithTies()` after `Limit` or `LimitParam` to emit
`FETCH FIRST ... ROWS WITH TIES` (including every row that ties with the last
row of the page under `ORDER BY`). SQLite returns `gooq.ErrWithTiesUnsupported`;
calling `WithTies` without a limit returns `gooq.ErrWithTiesRequiresLimit`.

## Row locking

The locking clauses `ForUpdate`, `ForShare`, and `SkipLocked` are emitted for
PostgreSQL. SQLite has no row-locking clause, so they are silently omitted when
the query is rendered for SQLite. Apply them at the end of the chain.

```go
query := gooq.Select1(db.Book.Id).
    From(db.Book).
    Where(db.Book.Status.EQ(db.BookStatusDraft)).
    ForUpdate().
    SkipLocked()
```

```sql
SELECT "book"."id" FROM "book" WHERE "book"."status" = $1 FOR UPDATE SKIP LOCKED
```

Use `ForShare` for a shared lock that blocks writers but allows other readers.

## Terminal methods

A finished `SELECT` is turned into SQL or executed with one of:

- `SQL()` — render SQL and arguments for the default dialect, returning
  `(string, []any, error)`.
- `SQLFor(dialect)` — render for a specific dialect, for example
  `gooq.Postgres()` or `gooq.SQLite()`.
- `Using(dialect)` — bind the query to a dialect before fetching.
- `Fetch(ctx, conn)` — return all rows.
- `FetchOne(ctx, conn)` — return the first row, or `sql.ErrNoRows` when empty.
- `FetchSingle(ctx, conn)` — return exactly one row; returns `sql.ErrNoRows` when
  empty and `gooq.ErrTooManyRows` when more than one row matches.
- `FetchOptional(ctx, conn)` — return `(row, found, error)`, with `found` false
  when no row matches, and `gooq.ErrTooManyRows` when more than one matches.

```go
rows, err := gooq.Select2(db.Book.Id, db.Book.Title).
    From(db.Book).
    Where(db.Book.InPrint.EQ(true)).
    Fetch(ctx, conn)
```

For mapping rows into structs, see
[Fetching and mapping](/gooq/reference/fetching-and-mapping/).
