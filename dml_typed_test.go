package gooq

import (
	"errors"
	"reflect"
	"testing"
)

func TestTypedFieldAssignments(t *testing.T) {
	t.Run("SetField, SetNull, SetDefault, SetSubquery", func(t *testing.T) {
		sub := Select1(Author.ID).From(Author).Where(Author.Name.EQ("Ada"))

		q := Update(Book).
			Set(Book.Title.SetField(Author.Name)).
			Set(Book.Price.SetNull()).
			Set(Book.AuthorID.SetSubquery(sub)).
			From(Author).
			Where(Book.ID.EQ(99))

		gotPG, argsPG, err := q.SQLFor(Postgres())
		if err != nil {
			t.Fatalf("postgres err: %v", err)
		}
		wantPG := `UPDATE "book" SET "title" = "author"."name", "price" = NULL, "author_id" = (SELECT "author"."id" FROM "author" WHERE "author"."name" = $1) FROM "author" WHERE "book"."id" = $2`
		if gotPG != wantPG {
			t.Errorf("postgres = %q, want %q", gotPG, wantPG)
		}
		if !reflect.DeepEqual(argsPG, []any{"Ada", int64(99)}) {
			t.Errorf("args = %#v", argsPG)
		}

		defQ := Update(Book).Set(Book.Price.SetDefault()).Where(Book.ID.EQ(1))
		gotDef, _, err := defQ.SQLFor(Postgres())
		if err != nil {
			t.Fatalf("SetDefault postgres err: %v", err)
		}
		if want := `UPDATE "book" SET "price" = DEFAULT WHERE "book"."id" = $1`; gotDef != want {
			t.Errorf("SetDefault postgres = %q, want %q", gotDef, want)
		}
		if _, _, err := defQ.SQLFor(SQLite()); !errors.Is(err, ErrDefaultExprUnsupported) {
			t.Errorf("SetDefault sqlite err = %v, want ErrDefaultExprUnsupported", err)
		}
	})

	t.Run("nil assignment operands fail cleanly", func(t *testing.T) {
		cases := []Statement{
			Update(Book).Set(Book.Title.SetField(nil)),
			Update(Book).Set(Book.AuthorID.SetSubquery(nil)),
			InsertInto(Book).Set(Book.Title.Set("x")).OnConflict(Book.ID).DoUpdateSet(SetToExcluded(nil)),
		}
		for i, c := range cases {
			if _, _, err := c.SQL(); !errors.Is(err, ErrNilOperand) {
				t.Errorf("case %d err = %v, want ErrNilOperand", i, err)
			}
		}
	})
}

func TestTypedInsertColumns1To8(t *testing.T) {
	q2 := InsertInto(Book).
		Columns2(Book.Title, Book.Price).
		Values("Dune", 15.5).
		Values("Foundation", 12.0)

	gotSQL, args, err := q2.SQLFor(Postgres())
	if err != nil {
		t.Fatalf("Columns2 err: %v", err)
	}
	wantSQL := `INSERT INTO "book" ("title", "price") VALUES ($1, $2), ($3, $4)`
	if gotSQL != wantSQL {
		t.Errorf("sql = %q, want %q", gotSQL, wantSQL)
	}
	if !reflect.DeepEqual(args, []any{"Dune", 15.5, "Foundation", 12.0}) {
		t.Errorf("args = %#v", args)
	}

	// Typed INSERT ... SELECT
	src := Select2(Author.Name, Raw[float64]("0")).From(Author)
	qSel := InsertInto(Book).Columns2(Book.Title, Book.Price).Select(src).Returning1(Book.ID)
	selSQL, _, err := qSel.SQLFor(Postgres())
	if err != nil {
		t.Fatalf("Columns2.Select err: %v", err)
	}
	wantSel := `INSERT INTO "book" ("title", "price") SELECT "author"."name", 0 FROM "author" RETURNING "id"`
	if selSQL != wantSel {
		t.Errorf("sql = %q, want %q", selSQL, wantSel)
	}

	// Columns8 smoke test
	c := func(name string) Field[int] { return NewField[int](Book.TableImpl, name) }
	q8 := InsertInto(Book).
		Columns8(c("a"), c("b"), c("c"), c("d"), c("e"), c("f"), c("g"), c("h")).
		Values(1, 2, 3, 4, 5, 6, 7, 8)
	got8, args8, err := q8.SQLFor(SQLite())
	if err != nil {
		t.Fatalf("Columns8 err: %v", err)
	}
	if want := `INSERT INTO "book" ("a", "b", "c", "d", "e", "f", "g", "h") VALUES (?, ?, ?, ?, ?, ?, ?, ?)`; got8 != want {
		t.Errorf("Columns8 sql = %q, want %q", got8, want)
	}
	if len(args8) != 8 {
		t.Errorf("Columns8 args len = %d, want 8", len(args8))
	}

	// Mixing Values and Select records ErrConflictingInsertSource rather than silently dropping rows.
	mixed := InsertInto(Book).Columns1(Book.Title).Values("A").Select(Select1(Author.Name).From(Author))
	if _, _, err := mixed.SQL(); !errors.Is(err, ErrConflictingInsertSource) {
		t.Errorf("Values().Select() err = %v, want ErrConflictingInsertSource", err)
	}

	// Zero-value safety
	var zero2 InsertValuesStep2[string, float64]
	if _, _, err := zero2.Values("x", 1).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Errorf("zero2.Values err = %v, want ErrNilOperand", err)
	}
}

func TestFullOnConflictClauses(t *testing.T) {
	t.Run("partial index target WHERE and DO UPDATE Set/Where", func(t *testing.T) {
		q := InsertInto(Book).
			Columns2(Book.Title, Book.Price).
			Values("Go", 29.0).
			OnConflict(Book.Title).
			Where(Book.Price.GT(0)).
			DoUpdateSet(SetToExcluded(Book.Title)).
			Set(Book.Price.Set(35.0)).
			Where(Book.Price.LT(100)).
			Returning1(Book.ID)

		gotPG, argsPG, err := q.SQLFor(Postgres())
		if err != nil {
			t.Fatalf("postgres err: %v", err)
		}
		wantPG := `INSERT INTO "book" ("title", "price") VALUES ($1, $2) ON CONFLICT ("title") WHERE "book"."price" > $3 DO UPDATE SET "title" = EXCLUDED."title", "price" = $4 WHERE "book"."price" < $5 RETURNING "id"`
		if gotPG != wantPG {
			t.Errorf("postgres = %q, want %q", gotPG, wantPG)
		}
		if !reflect.DeepEqual(argsPG, []any{"Go", 29.0, 0.0, 35.0, 100.0}) {
			t.Errorf("argsPG = %#v", argsPG)
		}

		gotSQLite, argsSQLite, err := q.SQLFor(SQLite())
		if err != nil {
			t.Fatalf("sqlite err: %v", err)
		}
		wantSQLite := `INSERT INTO "book" ("title", "price") VALUES (?, ?) ON CONFLICT ("title") WHERE "book"."price" > ? DO UPDATE SET "title" = excluded."title", "price" = ? WHERE "book"."price" < ? RETURNING "id"`
		if gotSQLite != wantSQLite {
			t.Errorf("sqlite = %q, want %q", gotSQLite, wantSQLite)
		}
		if !reflect.DeepEqual(argsSQLite, []any{"Go", 29.0, 0.0, 35.0, 100.0}) {
			t.Errorf("argsSQLite = %#v", argsSQLite)
		}
	})

	t.Run("OnConflictOnConstraint PG vs SQLite", func(t *testing.T) {
		q := InsertInto(Book).
			Columns1(Book.Title).
			Values("Go").
			OnConflictOnConstraint("book_title_key").
			DoUpdateSet(SetToExcluded(Book.Title))

		gotPG, _, err := q.SQLFor(Postgres())
		if err != nil {
			t.Fatalf("postgres err: %v", err)
		}
		wantPG := `INSERT INTO "book" ("title") VALUES ($1) ON CONFLICT ON CONSTRAINT "book_title_key" DO UPDATE SET "title" = EXCLUDED."title"`
		if gotPG != wantPG {
			t.Errorf("postgres = %q, want %q", gotPG, wantPG)
		}

		if _, _, err := q.SQLFor(SQLite()); !errors.Is(err, ErrConflictConstraintUnsupported) {
			t.Errorf("sqlite err = %v, want ErrConflictConstraintUnsupported", err)
		}

		empty := InsertInto(Book).Columns1(Book.Title).Values("Go").OnConflictOnConstraint("").DoNothing()
		if _, _, err := empty.SQL(); !errors.Is(err, ErrNilOperand) {
			t.Errorf("empty constraint err = %v, want ErrNilOperand", err)
		}
	})

	t.Run("nil guards and zero-value conflict steps", func(t *testing.T) {
		var zeroTarget InsertConflictTargetStep
		var zeroUpdate InsertConflictUpdateStep
		cases := []struct {
			stmt Statement
			want error
		}{
			{InsertInto(Book).Columns1(Book.Title).Values("x").OnConflict(Book.Title).Where(nil).DoNothing(), ErrNilOperand},
			{InsertInto(Book).Columns1(Book.Title).Values("x").OnConflict().Where(True()).DoNothing(), ErrMissingConflictTarget},
			{InsertInto(Book).Columns1(Book.Title).Values("x").OnConflict(Book.Title).DoUpdateSet(SetToExcluded(Book.Title)).Where(nil), ErrNilOperand},
			{InsertInto(Book).Columns1(Book.Title).Values("x").OnConflict(Book.Title).DoUpdateSet(SetToExcluded(Book.Title)).Set(nil), ErrInvalidAssignment},
			{zeroTarget.Where(True()).DoNothing(), ErrNilOperand},
			{zeroUpdate.Set(Book.Title.Set("a")), ErrNilOperand},
			{zeroUpdate.Where(True()), ErrNilOperand},
		}
		for i, tc := range cases {
			if _, _, err := tc.stmt.SQL(); !errors.Is(err, tc.want) {
				t.Errorf("case %d err = %v, want %v", i, err, tc.want)
			}
		}
	})
}
