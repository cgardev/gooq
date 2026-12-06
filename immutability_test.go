package gooq

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"runtime"
	"testing"
)

func assertStmtSQL(t *testing.T, s Statement, wantSQL string, wantArgs ...any) {
	t.Helper()
	gotSQL, gotArgs, err := s.SQL()
	if err != nil {
		t.Fatalf("SQL() unexpected error: %v", err)
	}
	if gotSQL != wantSQL {
		t.Errorf("sql = %q, want %q", gotSQL, wantSQL)
	}
	if len(gotArgs) != len(wantArgs) {
		t.Fatalf("got %d args %#v, want %d %#v", len(gotArgs), gotArgs, len(wantArgs), wantArgs)
	}
	for i := range gotArgs {
		if !reflect.DeepEqual(gotArgs[i], wantArgs[i]) {
			t.Errorf("arg[%d] = %#v, want %#v", i, gotArgs[i], wantArgs[i])
		}
	}
}

func TestBuilderImmutability(t *testing.T) {
	t.Run("select branching preserves base", func(t *testing.T) {
		base := Select1(Author.ID).From(Author).Where(Author.Name.EQ("Ada"))
		withAnd := base.And(Author.ID.GT(1))
		withOr := base.Or(Author.ID.LT(0))
		withLimit := base.Limit(5)
		withSQLite := base.Using(SQLite())

		assertStmtSQL(t, base, `SELECT "author"."id" FROM "author" WHERE "author"."name" = $1`, "Ada")
		assertStmtSQL(t, withAnd, `SELECT "author"."id" FROM "author" WHERE ("author"."name" = $1 AND "author"."id" > $2)`, "Ada", int64(1))
		assertStmtSQL(t, withOr, `SELECT "author"."id" FROM "author" WHERE ("author"."name" = $1 OR "author"."id" < $2)`, "Ada", int64(0))
		assertStmtSQL(t, withLimit, `SELECT "author"."id" FROM "author" WHERE "author"."name" = $1 LIMIT 5`, "Ada")
		assertStmtSQL(t, withSQLite, `SELECT "author"."id" FROM "author" WHERE "author"."name" = ?`, "Ada")
	})

	t.Run("select join and locking branching preserves base", func(t *testing.T) {
		base := Select1(Book.ID).From(Book)
		joined := base.Join(Author).On(Book.AuthorID.EQField(Author.ID))
		locked := base.ForUpdate().SkipLocked()

		assertStmtSQL(t, base, `SELECT "book"."id" FROM "book"`)
		assertStmtSQL(t, joined, `SELECT "book"."id" FROM "book" JOIN "author" ON "book"."author_id" = "author"."id"`)
		assertStmtSQL(t, locked, `SELECT "book"."id" FROM "book" FOR UPDATE SKIP LOCKED`)
	})

	t.Run("insert branching preserves base", func(t *testing.T) {
		base := InsertInto(Author).Columns(Author.Name).Values("Ada")
		twoRows := base.Values("Grace")
		withUpsert := base.OnConflictDoNothing()
		withRet := base.Returning(Author.ID)

		assertStmtSQL(t, base, `INSERT INTO "author" ("name") VALUES ($1)`, "Ada")
		assertStmtSQL(t, twoRows, `INSERT INTO "author" ("name") VALUES ($1), ($2)`, "Ada", "Grace")
		assertStmtSQL(t, withUpsert, `INSERT INTO "author" ("name") VALUES ($1) ON CONFLICT DO NOTHING`, "Ada")
		assertStmtSQL(t, withRet, `INSERT INTO "author" ("name") VALUES ($1) RETURNING "id"`, "Ada")
	})

	t.Run("update and delete branching preserves base", func(t *testing.T) {
		uBase := Update(Author).Set(Author.Name.Set("Ada"))
		uWhere := uBase.Where(Author.ID.EQ(1))
		uRet := uBase.Returning(Author.ID)
		assertStmtSQL(t, uBase, `UPDATE "author" SET "name" = $1`, "Ada")
		assertStmtSQL(t, uWhere, `UPDATE "author" SET "name" = $1 WHERE "author"."id" = $2`, "Ada", int64(1))
		assertStmtSQL(t, uRet, `UPDATE "author" SET "name" = $1 RETURNING "id"`, "Ada")

		dBase := DeleteFrom(Author)
		dWhere := dBase.Where(Author.ID.EQ(1))
		dRet := dBase.Returning(Author.ID)
		assertStmtSQL(t, dBase, `DELETE FROM "author"`)
		assertStmtSQL(t, dWhere, `DELETE FROM "author" WHERE "author"."id" = $1`, int64(1))
		assertStmtSQL(t, dRet, `DELETE FROM "author" RETURNING "id"`)
	})
}

func TestNilGuards(t *testing.T) {
	cases := []struct {
		name string
		sql  func() (string, []any, error)
		want error
	}{
		{"select nil projection", func() (string, []any, error) { return Select1[int64](nil).From(Author).SQL() }, ErrNilOperand},
		{"select nil from", func() (string, []any, error) { return Select1(Author.ID).From(nil).SQL() }, ErrNilTable},
		{"select nil join", func() (string, []any, error) { return Select1(Author.ID).From(Author).Join(nil).On(True()).SQL() }, ErrNilTable},
		{"select nil union", func() (string, []any, error) { return Select1(Author.ID).From(Author).Union(nil).SQL() }, ErrNilOperand},
		{"insert nil table", func() (string, []any, error) { return InsertInto(nil).Columns(Author.Name).Values("a").SQL() }, ErrNilTable},
		{"update nil table", func() (string, []any, error) { return Update(nil).Set(Author.Name.Set("a")).SQL() }, ErrNilTable},
		{"update nil assignment", func() (string, []any, error) { return Update(Author).Set(nil).SQL() }, ErrInvalidAssignment},
		{"delete nil table", func() (string, []any, error) { return DeleteFrom(nil).SQL() }, ErrNilTable},
		{"delete nil and", func() (string, []any, error) { return DeleteFrom(Author).Where(True()).And(nil).SQL() }, ErrNilOperand},
		{"update nil where", func() (string, []any, error) { return Update(Author).Set(Author.Name.Set("a")).Where(nil).SQL() }, ErrNilOperand},
		{"select nil on", func() (string, []any, error) { return Select1(Author.ID).From(Author).Join(Book).On(nil).SQL() }, ErrNilOperand},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := tc.sql()
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestWithTxLifecycle(t *testing.T) {
	ctx := context.Background()

	t.Run("commits on nil error", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		if err := WithTx(ctx, db, func(*sql.Tx) error { return nil }); err != nil {
			t.Fatalf("WithTx commit error: %v", err)
		}
		if fakeTxCommitted != 1 || fakeTxRolled != 0 {
			t.Fatalf("committed=%d rolled=%d, want 1, 0", fakeTxCommitted, fakeTxRolled)
		}
	})

	t.Run("rolls back and joins rollback error on failure", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		boom := errors.New("boom")
		rbErr := errors.New("rollback failed")
		fakeRollbackErr = rbErr

		err := WithTx(ctx, db, func(*sql.Tx) error { return boom })
		if !errors.Is(err, boom) || !errors.Is(err, rbErr) {
			t.Fatalf("err = %v, want both boom and rbErr", err)
		}
		if fakeTxRolled != 1 {
			t.Fatalf("rolled=%d, want 1", fakeTxRolled)
		}
	})

	t.Run("returns begin error", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()
		fakeBeginErr = errors.New("begin failed")

		if err := WithTx(ctx, db, func(*sql.Tx) error { return nil }); !errors.Is(err, fakeBeginErr) {
			t.Fatalf("err = %v, want begin failed", err)
		}
	})

	t.Run("rolls back and re-raises on panic", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		var caught any
		func() {
			defer func() { caught = recover() }()
			_ = WithTx(ctx, db, func(*sql.Tx) error { panic("explode") })
		}()
		if caught != "explode" || fakeTxRolled != 1 {
			t.Fatalf("caught=%v rolled=%d, want explode, 1", caught, fakeTxRolled)
		}
	})

	t.Run("rolls back on runtime.Goexit without leaking connection", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()
		db.SetMaxOpenConns(1)

		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = WithTx(ctx, db, func(*sql.Tx) error {
				runtime.Goexit()
				return nil
			})
		}()
		<-done

		if fakeTxRolled != 1 {
			t.Fatalf("rolled=%d after runtime.Goexit, want 1", fakeTxRolled)
		}
	})
}
