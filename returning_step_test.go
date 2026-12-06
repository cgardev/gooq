package gooq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
)

func TestReturningStepTypedAndFluentFetch(t *testing.T) {
	type bookOut struct {
		ID    int64  `db:"id"`
		Title string `db:"title"`
	}

	ctx := context.Background()

	t.Run("INSERT UPDATE DELETE Returning1..6 SQL", func(t *testing.T) {
		f1 := Book.ID
		f2 := Book.Title
		f3 := Book.AuthorID
		f4 := Book.Price
		f5 := NewField[string](Book.TableImpl, "c5")
		f6 := NewField[int64](Book.TableImpl, "c6")

		cases := []struct {
			name string
			stmt Statement
			want string
		}{
			{
				name: "insert default values returning1",
				stmt: InsertInto(Book).DefaultValues().Returning1(f1),
				want: `INSERT INTO "book" DEFAULT VALUES RETURNING "id"`,
			},
			{
				name: "insert returning2",
				stmt: InsertInto(Book).Set(Book.Title.Set("A")).Returning2(f1, f2),
				want: `INSERT INTO "book" ("title") VALUES ($1) RETURNING "id", "title"`,
			},
			{
				name: "insert returning aliased column preserves expression",
				stmt: InsertInto(Book).Set(Book.Title.Set("A")).Returning1(Book.Title.As("id")),
				want: `INSERT INTO "book" ("title") VALUES ($1) RETURNING "title" AS "id"`,
			},
			{
				name: "insert returning raw expression",
				stmt: InsertInto(Book).Set(Book.Title.Set("A")).Returning1(Raw[int64]("id + 1").As("next_id")),
				want: `INSERT INTO "book" ("title") VALUES ($1) RETURNING id + 1 AS "next_id"`,
			},
			{
				name: "insert returning6",
				stmt: InsertInto(Book).Set(Book.Title.Set("A")).Returning6(f1, f2, f3, f4, f5, f6),
				want: `INSERT INTO "book" ("title") VALUES ($1) RETURNING "id", "title", "author_id", "price", "c5", "c6"`,
			},
			{
				name: "update returning3",
				stmt: Update(Book).Set(Book.Title.Set("B")).Where(Book.ID.EQ(1)).Returning3(f1, f2, f3),
				want: `UPDATE "book" SET "title" = $1 WHERE "book"."id" = $2 RETURNING "id", "title", "author_id"`,
			},
			{
				name: "update returning4",
				stmt: Update(Book).Set(Book.Title.Set("B")).Returning4(f1, f2, f3, f4),
				want: `UPDATE "book" SET "title" = $1 RETURNING "id", "title", "author_id", "price"`,
			},
			{
				name: "delete returning5",
				stmt: DeleteFrom(Book).Where(Book.ID.EQ(1)).Returning5(f1, f2, f3, f4, f5),
				want: `DELETE FROM "book" WHERE "book"."id" = $1 RETURNING "id", "title", "author_id", "price", "c5"`,
			},
			{
				name: "delete returning6",
				stmt: DeleteFrom(Book).Where(Book.ID.EQ(1)).Returning6(f1, f2, f3, f4, f5, f6),
				want: `DELETE FROM "book" WHERE "book"."id" = $1 RETURNING "id", "title", "author_id", "price", "c5", "c6"`,
			},
		}

		for _, tc := range cases {
			got, _, err := tc.stmt.SQL()
			if err != nil {
				t.Fatalf("%s err: %v", tc.name, err)
			}
			if got != tc.want {
				t.Errorf("%s sql = %q, want %q", tc.name, got, tc.want)
			}
		}
	})

	t.Run("ReturningStep fetch methods", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		step := InsertInto(Book).Set(Book.Title.Set("Dune")).Returning2(Book.ID, Book.Title)

		queueRows([]string{"id", "title"}, []driver.Value{int64(7), "Dune"})
		row, err := step.FetchSingle(ctx, db)
		if err != nil {
			t.Fatalf("FetchSingle err: %v", err)
		}
		id, title := row.Unpack()
		if id != 7 || title != "Dune" {
			t.Fatalf("Unpack = (%d, %q), want (7, \"Dune\")", id, title)
		}

		queueRows([]string{"id", "title"})
		if _, err := step.FetchSingle(ctx, db); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("empty FetchSingle err = %v, want sql.ErrNoRows", err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(8), "Dune"})
		opt, ok, err := step.FetchOptional(ctx, db)
		if err != nil || !ok || opt.V1 != 8 {
			t.Fatalf("FetchOptional = (%+v, %v, %v)", opt, ok, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(9), "A"}, []driver.Value{int64(10), "B"})
		anyRow, ok, err := step.FetchAny(ctx, db)
		if err != nil || !ok || anyRow.V1 != 9 {
			t.Fatalf("FetchAny = (%+v, %v, %v)", anyRow, ok, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(9), "A"}, []driver.Value{int64(10), "B"})
		all, err := step.Fetch(ctx, db)
		if err != nil || len(all) != 2 {
			t.Fatalf("Fetch = (%+v, %v)", all, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(9), "A"})
		one, err := step.FetchOne(ctx, db)
		if err != nil || one.V1 != 9 {
			t.Fatalf("FetchOne = (%+v, %v)", one, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"})
		dto, err := step.FetchSingleInto[bookOut](ctx, db)
		if err != nil || dto.ID != 11 || dto.Title != "Go" {
			t.Fatalf("FetchSingleInto = (%+v, %v)", dto, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"})
		dtos, err := step.FetchInto[bookOut](ctx, db)
		if err != nil || len(dtos) != 1 {
			t.Fatalf("FetchInto = (%+v, %v)", dtos, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"})
		if _, err := step.FetchOneInto[bookOut](ctx, db); err != nil {
			t.Fatalf("FetchOneInto err: %v", err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"})
		if _, ok, err := step.FetchOptionalInto[bookOut](ctx, db); err != nil || !ok {
			t.Fatalf("FetchOptionalInto = (%v, %v)", ok, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"}, []driver.Value{int64(12), "Rust"})
		if d, ok, err := step.FetchAnyInto[bookOut](ctx, db); err != nil || !ok || d.ID != 11 {
			t.Fatalf("FetchAnyInto = (%+v, %v, %v)", d, ok, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"})
		if m, err := step.FetchMap[int64, bookOut](ctx, db, "id"); err != nil || m[11].Title != "Go" {
			t.Fatalf("FetchMap = (%+v, %v)", m, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"})
		if m, err := step.FetchMapBy(ctx, db, func(b bookOut) int64 { return b.ID }); err != nil || m[11].Title != "Go" {
			t.Fatalf("FetchMapBy = (%+v, %v)", m, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"})
		if g, err := step.FetchGroups[string, bookOut](ctx, db, "title"); err != nil || len(g["Go"]) != 1 {
			t.Fatalf("FetchGroups = (%+v, %v)", g, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"})
		if g, err := step.FetchGroupsBy(ctx, db, func(b bookOut) string { return b.Title }); err != nil || len(g["Go"]) != 1 {
			t.Fatalf("FetchGroupsBy = (%+v, %v)", g, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"})
		if titles, err := step.FetchAs(ctx, db, func(r Record2[int64, string]) string { return r.V2 }); err != nil || len(titles) != 1 || titles[0] != "Go" {
			t.Fatalf("FetchAs = (%+v, %v)", titles, err)
		}

		queueRows([]string{"id", "title"}, []driver.Value{int64(11), "Go"})
		count := 0
		for _, err := range step.FetchSeqInto[bookOut](ctx, db) {
			if err != nil {
				t.Fatalf("FetchSeqInto err: %v", err)
			}
			count++
		}
		if count != 1 {
			t.Fatalf("FetchSeqInto count = %d, want 1", count)
		}

		// Dynamic Returning copies caller field slice so later mutation cannot corrupt scan types.
		fields := []AnyField{Book.Title}
		dyn := Update(Book).Set(Book.Title.Set("Go")).Returning(fields...)
		fields[0] = Book.ID
		queueRows([]string{"title"}, []driver.Value{"Go"})
		rec, err := dyn.FetchSingle(ctx, db)
		if err != nil {
			t.Fatalf("dynamic Returning FetchSingle err: %v", err)
		}
		gotTitle, err := rec.Field(Book.Title)
		if err != nil || gotTitle != "Go" {
			t.Fatalf("rec.Field(Book.Title) = (%q, %v)", gotTitle, err)
		}

		// Execute still works on ReturningStep.
		if _, err := dyn.Using(SQLite()).Execute(ctx, db); err != nil {
			t.Fatalf("ReturningStep.Execute err: %v", err)
		}
	})
}

func TestDMLStepZeroValueSafety(t *testing.T) {
	var (
		zeroInsertSet   InsertSetStep
		zeroInsertVals  InsertValuesStep
		zeroInsertMore  InsertSetMoreStep
		zeroInsertConf  InsertOnConflictStep
		zeroInsertAct   InsertConflictActionStep
		zeroInsertRet   InsertReturningStep
		zeroInsertFin   InsertFinalStep
		zeroUpdateSet   UpdateSetStep
		zeroUpdateMore  UpdateSetMoreStep
		zeroUpdateWhere UpdateWhereStep
		zeroUpdateCond  UpdateConditionStep
		zeroUpdateRet   UpdateReturningStep
		zeroUpdateFin   UpdateFinalStep
		zeroDeleteWhere DeleteWhereStep
		zeroDeleteCond  DeleteConditionStep
		zeroDeleteRet   DeleteReturningStep
		zeroDeleteFin   DeleteFinalStep
		zeroRetStep     ReturningStep[Record1[int64]]
	)

	stmts := []Statement{
		zeroInsertSet.DefaultValues(),
		zeroInsertSet.Columns(Book.ID),
		zeroInsertSet.Set(Book.Title.Set("x")),
		zeroInsertVals, zeroInsertVals.Values(1), zeroInsertVals.Select(Select1(Book.ID)),
		zeroInsertMore, zeroInsertMore.Set(Book.Title.Set("x")),
		zeroInsertConf, zeroInsertConf.OnConflictDoNothing(),
		zeroInsertAct.DoNothing(), zeroInsertAct.DoUpdateSet(Book.Title.Set("x")),
		zeroInsertRet, zeroInsertRet.Returning(Book.ID),
		zeroInsertFin, zeroInsertFin.Using(SQLite()),
		zeroUpdateSet.Set(Book.Title.Set("x")),
		zeroUpdateMore, zeroUpdateMore.Set(Book.Title.Set("x")), zeroUpdateMore.From(Author),
		zeroUpdateWhere, zeroUpdateWhere.Where(True()),
		zeroUpdateCond, zeroUpdateCond.And(True()), zeroUpdateCond.Or(True()),
		zeroUpdateRet, zeroUpdateRet.Returning(Book.ID),
		zeroUpdateFin, zeroUpdateFin.Using(SQLite()),
		zeroDeleteWhere, zeroDeleteWhere.UsingTable(Author), zeroDeleteWhere.Where(True()),
		zeroDeleteCond, zeroDeleteCond.And(True()), zeroDeleteCond.Or(True()),
		zeroDeleteRet, zeroDeleteRet.Returning(Book.ID),
		zeroDeleteFin, zeroDeleteFin.Using(SQLite()),
		zeroRetStep, zeroRetStep.Using(SQLite()),
	}

	for i, s := range stmts {
		if _, _, err := s.SQL(); !errors.Is(err, ErrNilOperand) {
			t.Errorf("case %d: SQL() err = %v, want ErrNilOperand", i, err)
		}
	}

	if _, err := zeroRetStep.Execute(context.Background(), nil); !errors.Is(err, ErrNilOperand) {
		t.Errorf("zeroRetStep.Execute err = %v, want ErrNilOperand", err)
	}
}
