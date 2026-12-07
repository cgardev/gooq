---
title: Dialects
description: How gooq renders SQL for PostgreSQL (17 and 18) and SQLite, dialect-specific capabilities, and automatic dialect propagation via *gooq.DB.
---

gooq targets PostgreSQL (tested against major versions 17 and 18) and SQLite.
Every statement is an immutable AST that renders cleanly for either dialect.

## Selecting a dialect

Choose a dialect in one of three ways (ordered from highest to lowest
precedence):

1. Explicit `.Using(d)` on a statement (or `.SQLFor(d)` for rendering only).
2. The dialect configured on `*gooq.DB` (`gooq.NewDB(conn, gooq.SQLite())`),
   which propagates automatically to every statement executed through it.
3. The default dialect (`gooq.Postgres()`).

```go
qdb := gooq.NewDB(sqliteConn, gooq.SQLite())
// Automatically renders with SQLite "?" placeholders:
rows, err := gooq.Select1(db.Book.Id).From(db.Book).Fetch(ctx, qdb)
```

## Placeholder styles and literals

- **Placeholders:** PostgreSQL uses `$1, $2, ...`; SQLite uses `?`.
- **Identifier quoting:** Both quote identifiers with double quotes (`"book"."title"`).
- **Boolean literals:** PostgreSQL renders `TRUE` / `FALSE`; SQLite renders `1` / `0`.
- **Upsert excluded row:** `gooq.SetToExcluded(col)` renders `EXCLUDED."col"` on
  PostgreSQL and `excluded."col"` on SQLite.
- **Dialect-aware casts:** `gooq.CastType(expr, gooq.SQLInt8)` renders `BIGINT`
  on PostgreSQL and `INTEGER` on SQLite.

## Capability matrix and sentinel errors

When a PostgreSQL-only feature is rendered for SQLite, gooq surfaces a clear
sentinel error rather than emitting invalid SQL:

| Feature | PostgreSQL 17 & 18 | SQLite |
| --- | --- | --- |
| `RETURNING` on INSERT/UPDATE/DELETE | Native | Native |
| `ON CONFLICT (...) DO UPDATE / DO NOTHING` | Native | Native |
| `ON CONFLICT ON CONSTRAINT` | Native | `ErrConflictConstraintUnsupported` |
| `SetDefault()` (`DEFAULT` expression) | Native | `ErrDefaultExprUnsupported` |
| `INTERSECT ALL` / `EXCEPT ALL` | Native | `ErrSetOpUnsupported` |
| `FILTER (WHERE ...)` & `STRING_AGG(... ORDER BY ...)` | Native | Native (SQLite 3.44+); `STRING_AGG(DISTINCT ...)` returns `ErrDistinctAggUnsupported` |
| `WINDOW "w" AS (...)` & typed frames | Native | Native |
| `WithinGroup(...)` (`WITHIN GROUP`) | Native | `ErrWithinGroupUnsupported` |
| JSON `->` / `->>` accessors | Native | Native (SQLite 3.38+) |
| JSONB operators (`@>`, `<@`, `?`, `?|`, `?&`, `||`, `-`, `#>`, `#>>`) | Native | `ErrJSONBOpUnsupported` |
| `ArrayField[T]`, `Array(...)`, `ArrayAgg(...)` | Native | `ErrArrayUnsupported` |
| `ForUpdate` / `ForShare` / `SkipLocked` | Native | Omitted (SQLite has no row locks) |
| `DELETE ... USING` (`UsingTable`) | Native | Omitted |
| `ILike` | `ILIKE` | `LIKE` |

## Drivers are separate from dialects

A dialect controls SQL rendering only; it never imports a driver. Blank-import
your chosen driver (`github.com/jackc/pgx/v5/stdlib`, `modernc.org/sqlite`,
etc.) and pass `*sql.DB`, `*sql.Tx`, or `*gooq.DB` to execution methods.
