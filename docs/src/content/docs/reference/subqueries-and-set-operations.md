---
title: Subqueries and Set Operations
description: EXISTS, typed IN subqueries, TypedScalarSubquery, and UNION, INTERSECT, and EXCEPT (including ALL variants) in gooq.
---

gooq lets a `SELECT` appear inside another query as a predicate, a typed scalar
value, or one arm of a compound set operation. Every `Select*Step[R]` satisfies
both `SelectQuery[R]` and `Subquery`.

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
