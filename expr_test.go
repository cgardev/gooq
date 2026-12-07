package gooq

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"
)

func TestExprValInlineAndSQLInlined(t *testing.T) {
	t.Run("Expr.Cast and AsExpr", func(t *testing.T) {
		e := ExprOf(Book.Price).Cast[string]("TEXT").AsExpr("price_text")
		got, _, err := Select1(e).From(Book).SQLFor(Postgres())
		if err != nil {
			t.Fatalf("Cast err: %v", err)
		}
		if want := `SELECT CAST("book"."price" AS TEXT) AS "price_text" FROM "book"`; got != want {
			t.Errorf("sql = %q, want %q", got, want)
		}
		if _, _, err := Select1(ExprOf[int64](nil)).SQL(); !errors.Is(err, ErrNilOperand) {
			t.Errorf("ExprOf(nil) err = %v, want ErrNilOperand", err)
		}
	})

	t.Run("Val and Inline", func(t *testing.T) {
		q := Select2(Val("hi"), Inline("it's")).Where(Book.Price.GTField(Inline(10.5)))
		gotPG, argsPG, err := q.SQLFor(Postgres())
		if err != nil {
			t.Fatalf("Val/Inline err: %v", err)
		}
		wantPG := `SELECT $1, 'it''s' WHERE "book"."price" > 10.5`
		if gotPG != wantPG {
			t.Errorf("sql = %q, want %q", gotPG, wantPG)
		}
		if len(argsPG) != 1 || argsPG[0] != "hi" {
			t.Errorf("args = %#v, want [\"hi\"]", argsPG)
		}
	})

	t.Run("SQLInlined formats all primitive and nullable types", func(t *testing.T) {
		ts := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)
		var nilPtr *int
		n := 7
		q := Select(
			Val(true),
			Val(int64(-5)),
			Val(uint64(9)),
			Val("O'Reilly"),
			Val(ts),
			Val(json.RawMessage(`{"a":1}`)),
			Val([]byte{0xab, 0xcd}),
			Val(sql.Null[string]{V: "ok", Valid: true}),
			Val(sql.Null[string]{}),
			Val(nilPtr),
			Val(&n),
		)

		gotPG, err := SQLInlinedFor(q, Postgres())
		if err != nil {
			t.Fatalf("SQLInlinedFor PG err: %v", err)
		}
		wantPG := `SELECT TRUE, -5, 9, 'O''Reilly', '2025-06-01T12:00:00Z', '{"a":1}', '\xabcd'::bytea, 'ok', NULL, NULL, 7`
		if gotPG != wantPG {
			t.Errorf("PG inlined = %q, want %q", gotPG, wantPG)
		}

		gotSQLite, err := SQLInlinedFor(q, SQLite())
		if err != nil {
			t.Fatalf("SQLInlinedFor SQLite err: %v", err)
		}
		wantSQLite := `SELECT 1, -5, 9, 'O''Reilly', '2025-06-01T12:00:00Z', '{"a":1}', X'abcd', 'ok', NULL, NULL, 7`
		if gotSQLite != wantSQLite {
			t.Errorf("SQLite inlined = %q, want %q", gotSQLite, wantSQLite)
		}

		if _, err := SQLInlined(nil); !errors.Is(err, ErrNilOperand) {
			t.Errorf("SQLInlined(nil) err = %v, want ErrNilOperand", err)
		}
		if _, err := SQLInlined(Select1(Val(math.NaN()))); !errors.Is(err, ErrUnsupportedInlineValue) {
			t.Errorf("NaN inline err = %v, want ErrUnsupportedInlineValue", err)
		}
		if _, err := SQLInlined(Select1(Val("bad\x00nul"))); !errors.Is(err, ErrUnsupportedInlineValue) {
			t.Errorf("NUL inline err = %v, want ErrUnsupportedInlineValue", err)
		}
		if _, err := SQLInlined(Select1(Val(struct{}{})).From(Book)); !errors.Is(err, ErrUnsupportedInlineValue) {
			t.Errorf("struct inline err = %v, want ErrUnsupportedInlineValue", err)
		}
	})
}

func TestCaseValueDistinctBetweenAndCovariantChaining(t *testing.T) {
	cv := CaseValue[string, int64](Book.Title).
		When("Go", 1).
		WhenField("Rust", Book.ID).
		Else(0).
		End()

	gotPG, argsPG, err := Select1(cv).From(Book).SQLFor(Postgres())
	if err != nil {
		t.Fatalf("CaseValue err: %v", err)
	}
	wantPG := `SELECT CASE "book"."title" WHEN $1 THEN CAST($2 AS BIGINT) WHEN $3 THEN "book"."id" ELSE CAST($4 AS BIGINT) END FROM "book"`
	if gotPG != wantPG {
		t.Errorf("CaseValue = %q, want %q", gotPG, wantPG)
	}
	if len(argsPG) != 4 {
		t.Errorf("args len = %d, want 4", len(argsPG))
	}

	// IsDistinctFrom, BetweenField, TypedScalarSubquery, InTypedSubquery
	sub := Select1(Author.ID).From(Author)
	q := Select2(Book.Title, TypedScalarSubquery(sub)).
		From(Book).
		Where(Book.Title.IsDistinctFrom("x")).
		And(Book.Title.IsNotDistinctFromField(Author.Name)).
		And(Book.Price.BetweenField(Val(1.0), Val(99.0))).
		And(Book.AuthorID.InTypedSubquery(sub))
	gotPred, _, err := q.SQLFor(Postgres())
	if err != nil {
		t.Fatalf("predicates err: %v", err)
	}
	wantPred := `SELECT "book"."title", (SELECT "author"."id" FROM "author") FROM "book" WHERE ((("book"."title" IS DISTINCT FROM $1 AND "book"."title" IS NOT DISTINCT FROM "author"."name") AND "book"."price" BETWEEN $2 AND $3) AND "book"."author_id" IN (SELECT "author"."id" FROM "author"))`
	if gotPred != wantPred {
		t.Errorf("predicates sql = %q, want %q", gotPred, wantPred)
	}

	// Covariant chaining on StringField, NumericField, TemporalField, JSONField
	tsCol := NewTemporalField(Book.TableImpl, "published_at")
	jsCol := NewJSONField(Book.TableImpl, "meta")
	chainedCond := Lower(Book.Title).Replace("a", "b").Contains("x").
		And(Book.Price.Mul(1.1).Add(5).GT(20)).
		And(tsCol.AddYears(1).Year().Add(1).GT(2025)).
		And(jsCol.GetAttributeAsText("tag").StartsWith("go"))
	if _, _, err := Select1(Book.ID).From(Book).Where(chainedCond).SQL(); err != nil {
		t.Fatalf("covariant chaining err: %v", err)
	}

	// Nil guards
	if _, _, err := Select1(CaseValue[string, int64](nil).When("a", 1).End()).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Errorf("CaseValue(nil) err = %v, want ErrNilOperand", err)
	}
	if _, _, err := Select1(Book.ID).Where(Book.Price.BetweenField(nil, Book.Price)).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Errorf("BetweenField(nil) err = %v, want ErrNilOperand", err)
	}
	if _, _, err := Select1(TypedScalarSubquery[int64](nil)).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Errorf("TypedScalarSubquery(nil) err = %v, want ErrNilOperand", err)
	}
}
