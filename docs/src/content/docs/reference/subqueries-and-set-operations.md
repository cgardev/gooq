---
title: Subqueries, CTEs, and Set Operations
description: CTEs (WITH / WITH RECURSIVE / MATERIALIZED), DerivedTable (AsTable), EXISTS, typed IN subqueries, TypedScalarSubquery, and UNION/INTERSECT/EXCEPT in gooq.
---

gooq lets a `SELECT` appear inside another query as a Common Table Expression
(CTE), an inline derived table, a predicate, a typed scalar value, or one arm
of a compound set operation. Every `Select*Step[R]` satisfies both
`SelectQuery[R]` and `Subquery`.

## Common Table Expressions (`With` / `WithRecursive`)

Declare CTEs with `AsCTE(name, query)` or `NameCTE(name).Columns(...).As(...)`
(plus `.AsMaterialized(...)` / `.AsNotMaterialized(...)` or `.Materialized()` /
`.NotMaterialized()`). A `CTE` satisfies `Table`, exposes `.As(alias)` for
self-joins, and projects typed columns via `.Field(col)`, `.NullField(col)`,
`.Column[T](name)`, and `.NullColumn[T](name)`:

```go
expensive := gooq.NameCTE("expensive").AsMaterialized(
	gooq.Select2(db.Book.AuthorId, db.Book.Price).
		From(db.Book).
		Where(db.Book.Price.GE(35.0)),
)

rows, err := gooq.With(expensive).
	Select2(db.Author.Name, expensive.Field(db.Book.Price)).
	From(db.Author).
	InnerJoin(expensive).On(db.Author.Id.EQField(expensive.Field(db.Book.AuthorId))).
	Fetch(ctx, qdb)
```

Chain multiple CTEs with `.With(nextCTE)` and start any `SELECT`, `INSERT`,
`UPDATE`, `DELETE`, or `MERGE` directly from the `WithStep` (or attach the
`WITH` clause to an existing query via `.Query(selectQuery)`).

### Recursive CTEs (`WithRecursive`)

`CTENameStep` itself satisfies `Table` and exposes `.Column[T]` / `.Field`, so
the recursive branch can reference the CTE cleanly before `.As(...)` completes
its definition:

```go
numsDef := gooq.NameCTE("nums").Columns("n")
n := gooq.NewNumericField[int64](gooq.NewTable("nums"), "n")

nums := numsDef.As(
	gooq.Select1(gooq.CastType(gooq.Val(int64(1)), gooq.SQLInt8)).
		UnionAll(
			gooq.Select1(n.Add(1)).
				From(numsDef).
				Where(n.LT(10)),
		),
)

rows, err := gooq.WithRecursive(nums).
	Select1(nums.Column[int64]("n")).
	From(nums).
	Fetch(ctx, qdb)
```

## Derived tables (`AsTable`)

Turn any `SELECT` query into a named inline table `(SELECT ...) AS "alias"`
using `.AsTable(alias)` or `gooq.AsTable(sub, alias)`:

```go
stats := gooq.Select2(
	db.Book.AuthorId,
	gooq.Avg(db.Book.Price).As("avg_price"),
).From(db.Book).GroupBy(db.Book.AuthorId).AsTable("stats")

rows, err := gooq.Select2(db.Author.Name, stats.Column[float64]("avg_price")).
	From(db.Author).
	InnerJoin(stats).On(db.Author.Id.EQField(stats.Field(db.Book.AuthorId))).
	Fetch(ctx, qdb)
```

## EXISTS and NOT EXISTS

`Exists` and `NotExists` wrap a subquery as a `Condition`:

```go
sub := gooq.Select1(db.Review.Id).
	From(db.Review).
	Where(db.Review.BookId.EQField(db.Book.Id))

query := gooq.Select1(db.Book.Title).
	From(db.Book).
	Where(gooq.Exists(sub))
```

## IN subqueries (`InTypedSubquery` and `InSubquery`)

Prefer `InTypedSubquery` / `NotInTypedSubquery` when comparing against a
single-column typed query `SelectQuery[Record1[T]]`, so the compiler enforces
that the subquery column type matches the outer field:

```go
prolific := gooq.Select1(db.Book.AuthorId).
	From(db.Book).
	GroupBy(db.Book.AuthorId).
	Having(gooq.Count(db.Book.Id).GT(int64(5)))

query := gooq.Select2(db.Author.Id, db.Author.Name).
	From(db.Author).
	Where(db.Author.Id.InTypedSubquery(prolific))
```

Untyped `InSubquery` / `NotInSubquery` remain available for dynamic subqueries.

## Scalar subqueries (`TypedScalarSubquery` and `ScalarSubquery`)

`TypedScalarSubquery(sub)` infers the result type `T` directly from a
`SelectQuery[Record1[T]]` and returns an `Expr[T]`:

```go
maxPrice := gooq.TypedScalarSubquery(
	gooq.Select1(gooq.Max(db.Book.Price)).From(db.Book),
)

query := gooq.Select2(db.Book.Title, maxPrice.As("max_price")).
	From(db.Book)
```

`ScalarSubquery[T](sub)` remains available for dynamic `Subquery` values.

## Set operations

`Union`, `UnionAll`, `Intersect`, `IntersectAll`, `Except`, and `ExceptAll`
combine two `SelectQuery[R]` queries of matching row type `R`:

```go
drafts := gooq.Select1(db.Book.Title).
	From(db.Book).
	Where(db.Book.Status.EQ(db.BookStatusDraft))

published := gooq.Select1(db.Book.Title).
	From(db.Book).
	Where(db.Book.Status.EQ(db.BookStatusInPrint))

combined := drafts.Union(published).
	OrderBy(db.Book.Title.Asc()).
	Limit(20)
```

- `IntersectAll` and `ExceptAll` render natively on PostgreSQL and return
  `gooq.ErrSetOpUnsupported` on SQLite.
- Compound `ORDER BY` terms automatically render unqualified output column
  names as required by PostgreSQL.
- Compound queries return `SelectSetOpOrderByStep[R]` /
  `SelectSetOpLimitStep[R]`, intentionally omitting row-locking methods
  (`ForUpdate`/`ForShare`) which PostgreSQL rejects on compound queries.
