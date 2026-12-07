---
title: Expressions and Operators
description: Typed fields, nullable fields, Expr[T], Val/Inline literals, JSONB operators, PostgreSQL arrays, custom converters, and SQLType casts.
---

Conditions and value expressions are built from methods on typed fields. Every
non-null column is a `Field[T]` (refined as `StringField`, `NumericField[T]`,
`TemporalField`, `JSONField`, or `ArrayField[T]`); nullable columns use
`NullField[T]` (and its matching `Null*Field` refinements). Both satisfy
`SelectField[ScanT]`, so `Select1..22`, `Returning1..6`, `Columns1..8`, and
`Record.Field` automatically infer `T` or `sql.Null[T]`.

## Comparisons and NULL-safe predicates

Each `Field[T]` and `NullField[T]` exposes value comparisons (`EQ`, `NE`, `GT`,
`LT`, `GE`, `LE`), column comparisons (`EQField`..`LEField`, plus
`*NullField` on nullable fields), `In`/`NotIn`, `Between`/`NotBetween`,
`BetweenField`/`NotBetweenField`, `IsNull`/`IsNotNull`, and NULL-safe
`IsDistinctFrom`/`IsNotDistinctFrom` (plus `*Field` variants):

```go
db.Book.Price.EQ(39.99)
db.Book.Price.IsDistinctFrom(39.99)          // "book"."price" IS DISTINCT FROM $1
db.Book.Price.BetweenField(minCol, maxCol)   // "book"."price" BETWEEN ... AND ...
db.Book.AuthorId.InTypedSubquery(
	gooq.Select1(db.Author.Id).From(db.Author),
)
```

## Nullable fields (`NullField[T]` and `Nullable`)

`NullField[T]` (and `NullStringField`, `NullNumericField[T]`,
`NullTemporalField`, `NullJSONField`) take plain `T` values in predicates —
avoiding `sql.Null[T]` noise in `WHERE` clauses — while scanning into
`sql.Null[T]` in projections:

```go
subtitle := gooq.NewNullStringField(db.Book.TableImpl, "subtitle")

rows, err := gooq.Select3(
	db.Book.Title,
	subtitle,                             // scans as sql.Null[string]
	subtitle.CoalesceString("untitled"),  // lifted to non-null StringField
).
	From(db.Book).
	Where(subtitle.Contains("Go")).
	Fetch(ctx, qdb)
```

Use `gooq.Nullable(col)` to lift a non-null `Field[T]` from the nullable side of
a `LEFT JOIN` into a `NullField[T]` so unmatched rows scan into `sql.Null[T]`.
On writes, `SetValue(sql.Null[T]{...})` assigns `NULL` when `!Valid` and the
bound value when `Valid`.

## `Expr[T]`, `Val`, and `Inline`

- `gooq.ExprOf(f)` wraps any `Field[T]` into concrete `Expr[T]`, exposing Go
  1.27 generic `.Cast[U](sqlType)` and `.CastType[U](sqlType)` methods plus
  `.AsExpr(alias)`.
- `gooq.Val(v)` creates a typed bound-parameter expression `Expr[T]`.
- `gooq.Inline(v)` formats a scalar value safely as an inline SQL literal
  (useful for partial-index predicates or planner constants), returning
  `ErrUnsupportedInlineValue` on unsafe values such as `NaN`, `Inf`, or NUL
  bytes.

```go
wholePrice := gooq.ExprOf(db.Book.Price).CastType(gooq.SQLInt8).AsExpr("whole_price")
constMatch := db.Book.Title.EQField(gooq.Inline("The Go Programming Language"))
```

## Covariant string, numeric, and temporal expressions

Operations on `StringField`, `NumericField[T]`, and `TemporalField` (and scalar
functions `Upper`, `Lower`, `Trim`, `Length`, `Abs`, `Round`, `Concat`) return
their refined field type so you can chain without losing specialized methods.
Use `AliasAs(alias)` to alias while preserving the refined type:

```go
prefix := gooq.Upper(db.Book.Title).
	Substring(1, 3).
	AliasAs("pfx") // still a StringField

nextWeek := db.Review.PostedAt.AddDays(7).Year() // NumericField[int64]
```

## JSON and PostgreSQL JSONB operators

`JSONField` and `NullJSONField` support portable `->`/`->>` extraction
(`GetAttribute`, `GetAttributeAsText`, `GetElement`, `GetElementAsText`) on both
PostgreSQL and SQLite, plus PostgreSQL JSONB operators (returning
`gooq.ErrJSONBOpUnsupported` on SQLite):

- `Contains(doc)` (`@>`), `ContainedBy(doc)` (`<@`)
- `HasKey(key)` (`?`), `HasAnyKey(keys...)` (`?|`), `HasAllKeys(keys...)` (`?&`)
- `ConcatJSON(doc)` (`||`), `DeleteKey(key)` (`-`)
- `ExtractPath(path...)` (`#>`), `ExtractPathText(path...)` (`#>>`)

```go
query := gooq.Select1(db.Book.Attributes.ExtractPathText("languages", "0")).
	From(db.Book).
	Where(db.Book.Attributes.Contains(json.RawMessage(`{"format":"paperback"}`))).
	And(db.Book.Attributes.HasAllKeys("format", "languages"))
```

## PostgreSQL arrays (`ArrayField[T]`)

`NewArrayField[T]`, `NewArrayFieldOf[T]` (for custom enum/domain element types
such as `"book_status"`), `Array(vals...)`, `ArrayOf(pgElemType, vals...)`, and
`ArrayAgg(field)` model PostgreSQL array columns and expressions with zero
external driver dependencies (binding via `ARRAY[CAST($1 AS ...), ...]` and
scanning PostgreSQL array text literals into `[]T`). On SQLite they return
`gooq.ErrArrayUnsupported`:

- `ArrayContains(vals...)` (`@>`), `ArrayContainedBy(vals...)` (`<@`),
  `ArrayOverlaps(vals...)` (`&&`)
- `Any(v)` (`$1 = ANY(col)`), `All(v)` (`$1 = ALL(col)`)
- `ArrayLength()`, `Cardinality()`, and `ArrayAgg(field)`

## Custom type converters (`Converter[DB, U]`)

`ConvertedField[DB, U](col, conv)` adapts any column `Field[DB]` to a domain
type `U` across predicates, assignments, and `SELECT`/`RETURNING` scans:

```go
type Cents int64

priceCents := gooq.ConvertedField(db.Book.Price, gooq.ConverterFuncs[float64, Cents]{
	FromFunc: func(d float64) (Cents, error) { return Cents(math.Round(d * 100)), nil },
	ToFunc:   func(c Cents) (float64, error) { return float64(c) / 100.0, nil },
})

row, err := gooq.Select1(priceCents).
	From(db.Book).
	Where(priceCents.EQ(3999)).
	FetchSingle(ctx, qdb)
```

## Dialect-aware casts (`SQLType[T]`)

`CastType(field, sqlType)` and `expr.CastType(sqlType)` emit dialect-specific
SQL type names for PostgreSQL and SQLite using built-in descriptors (`SQLText`,
`SQLInt4`, `SQLInt8`, `SQLFloat8`, `SQLBool`, `SQLNumeric`, `SQLTimestamp`,
`SQLTimestamptz`, `SQLJSON`, `SQLJSONB`, `SQLUUID`, `SQLBytea`) or
`CustomSQLType[T](pgName, sqliteName)`.

## Combining conditions and raw SQL

Combine conditions with `And`, `Or`, and `Not` (method or free-function form),
plus `True()` and `False()`. When a dialect-specific fragment is not covered by
the typed builders, use `Raw[T]`, `RawValue[T](sql, args...)`, or
`RawCondition`.
