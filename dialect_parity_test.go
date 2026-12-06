package gooq

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type customTextValuer int64

func (c customTextValuer) Value() (driver.Value, error) { return "custom", nil }

func TestDialectParityFixes(t *testing.T) {
	t.Run("like escape clause per dialect", func(t *testing.T) {
		c := Book.Title.Contains("10%_\\")
		assertSQL(t, Postgres(), c, `"book"."title" LIKE $1 ESCAPE E'\\'`, `%10\%\_\\%`)
		assertSQL(t, SQLite(), c, `"book"."title" LIKE ? ESCAPE '\'`, `%10\%\_\\%`)
	})

	t.Run("greatest least and zero-arg concat", func(t *testing.T) {
		g := Greatest(Book.Price, 10.0)
		l := Least(Book.Price, 50.0)
		assertSQL(t, Postgres(), g, `GREATEST("book"."price", $1)`, 10.0)
		assertSQL(t, SQLite(), g, `MAX("book"."price", ?)`, 10.0)
		assertSQL(t, Postgres(), l, `LEAST("book"."price", $1)`, 50.0)
		assertSQL(t, SQLite(), l, `MIN("book"."price", ?)`, 50.0)
		assertSQL(t, SQLite(), Greatest(Book.Price), `("book"."price")`)
		assertSQL(t, SQLite(), Least(Book.Price), `("book"."price")`)
		assertSQL(t, Postgres(), Concat(), `''`)
		assertSQL(t, SQLite(), Concat(), `''`)
	})

	t.Run("case immutability and PostgreSQL bind typing", func(t *testing.T) {
		type pageCount int64
		base := Case[int64]().When(True(), 1)
		b1 := base.Else(2).End()
		b2 := base.ElseField(Book.AuthorID).End()
		assertSQL(t, Postgres(), b1, `CASE WHEN 1 = 1 THEN CAST($1 AS BIGINT) ELSE CAST($2 AS BIGINT) END`, int64(1), int64(2))
		assertSQL(t, SQLite(), b1, `CASE WHEN 1 = 1 THEN ? ELSE ? END`, int64(1), int64(2))
		assertSQL(t, Postgres(), b2, `CASE WHEN 1 = 1 THEN CAST($1 AS BIGINT) ELSE "book"."author_id" END`, int64(1))

		// Unsigned, named int, sql.NullByte, bool, bytea, json.RawMessage, time.Time, ELSE NULL.
		assertSQL(t, Postgres(), Case[uint32]().When(True(), 42).Else(0).End(),
			`CASE WHEN 1 = 1 THEN CAST($1 AS BIGINT) ELSE CAST($2 AS BIGINT) END`, uint32(42), uint32(0))
		assertSQL(t, Postgres(), Case[pageCount]().When(True(), 42).Else(0).End(),
			`CASE WHEN 1 = 1 THEN CAST($1 AS BIGINT) ELSE CAST($2 AS BIGINT) END`, pageCount(42), pageCount(0))
		assertSQL(t, Postgres(), Case[sql.NullByte]().When(True(), sql.NullByte{Byte: 7, Valid: true}).Else(sql.NullByte{}).End(),
			`CASE WHEN 1 = 1 THEN CAST($1 AS SMALLINT) ELSE CAST($2 AS SMALLINT) END`, sql.NullByte{Byte: 7, Valid: true}, sql.NullByte{})
		assertSQL(t, Postgres(), Case[int64]().When(True(), 42).ElseField(Raw[int64]("NULL")).End(),
			`CASE WHEN 1 = 1 THEN CAST($1 AS BIGINT) ELSE NULL END`, int64(42))
		assertSQL(t, Postgres(), Case[bool]().When(True(), true).Else(false).End(),
			`CASE WHEN 1 = 1 THEN CAST($1 AS BOOLEAN) ELSE CAST($2 AS BOOLEAN) END`, true, false)
		assertSQL(t, Postgres(), Case[bool]().When(True(), true).ElseField(Raw[bool]("NULL")).End(),
			`CASE WHEN 1 = 1 THEN CAST($1 AS BOOLEAN) ELSE NULL END`, true)
		assertSQL(t, Postgres(), Case[[]byte]().When(True(), []byte("a")).Else([]byte("b")).End(),
			`CASE WHEN 1 = 1 THEN CAST($1 AS BYTEA) ELSE CAST($2 AS BYTEA) END`, []byte("a"), []byte("b"))
		assertSQL(t, Postgres(), Case[json.RawMessage]().When(True(), json.RawMessage(`{"a":1}`)).Else(json.RawMessage(`{"b":2}`)).End(),
			`CASE WHEN 1 = 1 THEN CAST($1 AS JSONB) ELSE CAST($2 AS JSONB) END`, json.RawMessage(`{"a":1}`), json.RawMessage(`{"b":2}`))

		// Mixed with a column: non-numeric types must NOT be cast so PG preserves exact column type.
		ts := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		assertSQL(t, Postgres(), Case[time.Time]().When(False(), ts).ElseField(Book.CreatedAt).End(),
			`CASE WHEN 1 = 0 THEN $1 ELSE "book"."created_at" END`, ts)
		assertSQL(t, Postgres(), Case[json.RawMessage]().When(True(), json.RawMessage(`{"a":1}`)).ElseField(Book.Attributes).End(),
			`CASE WHEN 1 = 1 THEN $1 ELSE "book"."attributes" END`, json.RawMessage(`{"a":1}`))
		// Custom driver.Valuer is never guessed/cast.
		assertSQL(t, Postgres(), Case[customTextValuer]().When(True(), 1).Else(2).End(),
			`CASE WHEN 1 = 1 THEN $1 ELSE $2 END`, customTextValuer(1), customTextValuer(2))
	})

	t.Run("raw value placeholder validation skips literals and comments", func(t *testing.T) {
		f := RawValue[string](`COALESCE('?', "a?b", $$?$$, $tag$?$tag$, ?) -- ?`+"\n/* ? */", "ok")
		assertSQL(t, Postgres(), f, `COALESCE('?', "a?b", $$?$$, $tag$?$tag$, $1) -- ?`+"\n/* ? */", "ok")
		assertSQL(t, SQLite(), f, `COALESCE('?', "a?b", $$?$$, $tag$?$tag$, ?) -- ?`+"\n/* ? */", "ok")

		_, _, err := Select1(RawValue[int]("? + ?", 1)).SQL()
		if !errors.Is(err, ErrRawArgMismatch) {
			t.Fatalf("too few args err = %v, want ErrRawArgMismatch", err)
		}
		_, _, err = Select1(RawValue[int]("?", 1, 2)).SQL()
		if !errors.Is(err, ErrRawArgMismatch) {
			t.Fatalf("too many args err = %v, want ErrRawArgMismatch", err)
		}
	})

	t.Run("set operation wraps arms with limit or order by", func(t *testing.T) {
		q1 := Select1(Author.ID).From(Author).OrderBy(Author.ID.Asc()).Limit(1)
		q2 := Select1(Book.AuthorID).From(Book).Limit(2)
		u := q1.Union(q2)
		assertStmtSQL(t, u, `(SELECT "author"."id" FROM "author" ORDER BY "author"."id" ASC LIMIT 1) UNION (SELECT "book"."author_id" FROM "book" LIMIT 2)`)
		assertStmtSQL(t, u.Using(SQLite()), `SELECT * FROM (SELECT "author"."id" FROM "author" ORDER BY "author"."id" ASC LIMIT 1) UNION SELECT * FROM (SELECT "book"."author_id" FROM "book" LIMIT 2)`)
	})

	t.Run("upsert conflict target check on postgres and sqlite", func(t *testing.T) {
		q := InsertInto(Author).Columns(Author.Name).Values("Ada").OnDuplicateKeyUpdate(Author.Name.Set("Ada"))
		_, _, err := q.SQLFor(Postgres())
		if !errors.Is(err, ErrMissingConflictTarget) {
			t.Fatalf("PG OnDuplicateKeyUpdate err = %v, want ErrMissingConflictTarget", err)
		}
		assertStmtSQL(t, q.Using(SQLite()), `INSERT INTO "author" ("name") VALUES (?) ON CONFLICT DO UPDATE SET "name" = ?`, "Ada", "Ada")
	})
}
