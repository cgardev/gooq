package gooq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"testing"
)

type failingQuerier struct {
	err error
}

func (f failingQuerier) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, f.err
}

func (f failingQuerier) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, f.err
}

func TestDBClientDialectMappingAndHooks(t *testing.T) {
	ctx := context.Background()

	t.Run("dialect auto-propagation and explicit Using override", func(t *testing.T) {
		resetFake()
		rawDB := openFakeDB()
		defer rawDB.Close()

		sqliteClient := New(rawDB, SQLite())
		q := Select1(Book.Title).From(Book).Where(Book.ID.EQ(7))

		gotSQL, args, err := sqliteClient.SQL(q)
		if err != nil {
			t.Fatalf("db.SQL err: %v", err)
		}
		wantSQL := `SELECT "book"."title" FROM "book" WHERE "book"."id" = ?`
		if gotSQL != wantSQL {
			t.Errorf("sqlite db.SQL = %q, want %q", gotSQL, wantSQL)
		}
		if !reflect.DeepEqual(args, []any{int64(7)}) {
			t.Errorf("args = %#v", args)
		}

		// Explicit .Using(Postgres()) survives compound set operations.
		compSQL, _, err := sqliteClient.SQL(q.Using(Postgres()).IntersectAll(q))
		if err != nil {
			t.Fatalf("explicit Using + IntersectAll err: %v", err)
		}
		if compSQL != `SELECT "book"."title" FROM "book" WHERE "book"."id" = $1 INTERSECT ALL SELECT "book"."title" FROM "book" WHERE "book"."id" = $2` {
			t.Errorf("compSQL = %q", compSQL)
		}

		// RenderMapping must not rewrite table aliases that collide with mapped table names.
		aliasedTbl := NewTable("t").WithAlias("u")
		aliasedID := NewField[int64](aliasedTbl, "id")
		aliasClient := New(nil, Postgres(), WithRenderMapping(RenderMapping{
			Tables: map[string]string{"u": "users2"},
		}))
		aliasSQL, _, err := aliasClient.SQL(Select1(aliasedID).From(aliasedTbl))
		if err != nil {
			t.Fatalf("aliased mapping err: %v", err)
		}
		if want := `SELECT "u"."id" FROM "t" "u"`; aliasSQL != want {
			t.Errorf("aliased SQL = %q, want %q", aliasSQL, want)
		}

		// Panic inside After hook closes *sql.Rows so MaxOpenConns(1) does not leak.
		rawDB.SetMaxOpenConns(1)
		panicClient := New(rawDB, SQLite(), WithHooks(ExecuteHookFuncs{
			AfterFunc: func(context.Context, ExecuteEvent) { panic("after boom") },
		}))
		queueRows([]string{"x"}, []driver.Value{int64(1)})
		func() {
			defer func() { _ = recover() }()
			_, _ = panicClient.QueryContext(ctx, "SELECT 1")
		}()
		if inUse := rawDB.Stats().InUse; inUse != 0 {
			t.Errorf("InUse after After-hook panic = %d, want 0", inUse)
		}

		// Executing query against sqliteClient automatically renders SQLite SQL.
		queueRows([]string{"title"}, []driver.Value{"Go"})
		row, err := q.FetchSingle(ctx, sqliteClient)
		if err != nil || row.Unpack() != "Go" {
			t.Fatalf("FetchSingle = (%+v, %v)", row, err)
		}
		if last, _ := lastQuery(); last != wantSQL {
			t.Errorf("executed SQL = %q, want %q", last, wantSQL)
		}

		// FetchExists and FetchCount also inherit *DB dialect.
		queueRows([]string{"exists"}, []driver.Value{true})
		if ok, err := q.FetchExists(ctx, sqliteClient); err != nil || !ok {
			t.Fatalf("FetchExists = (%v, %v)", ok, err)
		}
		if last, _ := lastQuery(); last != `SELECT EXISTS (`+wantSQL+`)` {
			t.Errorf("FetchExists SQL = %q", last)
		}
	})

	t.Run("RenderMapping rewrites schemas and tables immutably", func(t *testing.T) {
		schemas := map[string]string{"": "tenant_42", "public": "tenant_42"}
		tables := map[string]string{"book": "book_v2"}
		client := New(nil, Postgres(), WithRenderMapping(RenderMapping{
			Schemas: schemas,
			Tables:  tables,
		}))
		// Mutating caller maps after construction must not affect client.
		schemas[""] = "mutated"
		tables["book"] = "mutated"

		sel := Select1(Book.Title).From(Book).Where(Book.ID.EQ(1))
		gotSel, _, err := client.SQL(sel)
		if err != nil {
			t.Fatalf("SELECT mapping err: %v", err)
		}
		wantSel := `SELECT "book_v2"."title" FROM "tenant_42"."book_v2" WHERE "book_v2"."id" = $1`
		if gotSel != wantSel {
			t.Errorf("SELECT mapped = %q, want %q", gotSel, wantSel)
		}

		ins := InsertInto(Book).Columns1(Book.Title).Values("Go").Returning1(Book.ID)
		gotIns, _, err := client.SQL(ins)
		if err != nil {
			t.Fatalf("INSERT mapping err: %v", err)
		}
		wantIns := `INSERT INTO "tenant_42"."book_v2" ("title") VALUES ($1) RETURNING "id"`
		if gotIns != wantIns {
			t.Errorf("INSERT mapped = %q, want %q", gotIns, wantIns)
		}

		upd := Update(Book).Set(Book.Title.Set("Go")).From(Author).Where(Book.AuthorID.EQField(Author.ID))
		gotUpd, _, err := client.SQL(upd)
		if err != nil {
			t.Fatalf("UPDATE mapping err: %v", err)
		}
		wantUpd := `UPDATE "tenant_42"."book_v2" SET "title" = $1 FROM "tenant_42"."author" WHERE "book_v2"."author_id" = "author"."id"`
		if gotUpd != wantUpd {
			t.Errorf("UPDATE mapped = %q, want %q", gotUpd, wantUpd)
		}

		del := DeleteFrom(Book).UsingTable(Author).Where(Book.AuthorID.EQField(Author.ID))
		gotDel, _, err := client.SQL(del)
		if err != nil {
			t.Fatalf("DELETE mapping err: %v", err)
		}
		wantDel := `DELETE FROM "tenant_42"."book_v2" USING "tenant_42"."author" WHERE "book_v2"."author_id" = "author"."id"`
		if gotDel != wantDel {
			t.Errorf("DELETE mapped = %q, want %q", gotDel, wantDel)
		}
	})

	t.Run("ExecuteHook order, context propagation, and translated error", func(t *testing.T) {
		type ctxKey struct{}
		var order []string
		var seenErr error

		h1 := ExecuteHookFuncs{
			BeforeFunc: func(ctx context.Context, ev ExecuteEvent) context.Context {
				order = append(order, "before-1")
				return context.WithValue(ctx, ctxKey{}, "from-h1")
			},
			AfterFunc: func(ctx context.Context, ev ExecuteEvent) {
				if ctx.Value(ctxKey{}) != "from-h1" {
					t.Errorf("ctx value lost in after-1")
				}
				seenErr = ev.Err
				order = append(order, "after-1")
			},
		}
		h2 := ExecuteHookFuncs{
			BeforeFunc: func(ctx context.Context, ev ExecuteEvent) context.Context {
				order = append(order, "before-2")
				return nil // returning nil must keep prior ctx
			},
			AfterFunc: func(ctx context.Context, ev ExecuteEvent) {
				order = append(order, "after-2")
			},
		}

		fq := failingQuerier{err: &fakePGError{state: "23505", msg: "duplicate key"}}
		base := New(fq, Postgres(), WithHooks(nil, h1))
		derived := base.WithHooks(h2)

		_, err := InsertInto(Book).Columns1(Book.Title).Values("Dup").Execute(ctx, derived)
		if !errors.Is(err, ErrUniqueViolation) {
			t.Fatalf("Execute err = %v, want ErrUniqueViolation", err)
		}
		if !errors.Is(seenErr, ErrUniqueViolation) {
			t.Fatalf("hook After saw err = %v, want ErrUniqueViolation", seenErr)
		}
		wantOrder := []string{"before-1", "before-2", "after-2", "after-1"}
		if !reflect.DeepEqual(order, wantOrder) {
			t.Errorf("hook order = %v, want %v", order, wantOrder)
		}
		// Copy-on-write: base has only h1.
		if len(base.hooks) != 1 || len(derived.hooks) != 2 {
			t.Errorf("hooks len base=%d derived=%d, want 1 and 2", len(base.hooks), len(derived.hooks))
		}
	})

	t.Run("nil *DB and nil querier guards", func(t *testing.T) {
		var nilDB *DB
		if nilDB.Dialect().Name() != "postgres" || nilDB.Querier() != nil {
			t.Error("nilDB accessors unexpected")
		}
		if _, _, err := nilDB.SQL(Select1(Book.ID)); !errors.Is(err, ErrNilDB) {
			t.Errorf("nilDB.SQL err = %v, want ErrNilDB", err)
		}
		if _, err := nilDB.QueryContext(ctx, "SELECT 1"); !errors.Is(err, ErrNilDB) {
			t.Errorf("nilDB.QueryContext err = %v, want ErrNilDB", err)
		}
		if _, err := nilDB.ExecContext(ctx, "SELECT 1"); !errors.Is(err, ErrNilDB) {
			t.Errorf("nilDB.ExecContext err = %v, want ErrNilDB", err)
		}

		noQ := New(nil, nil)
		if _, err := noQ.ExecContext(ctx, "SELECT 1"); !errors.Is(err, ErrNilDB) {
			t.Errorf("New(nil).ExecContext err = %v, want ErrNilDB", err)
		}
		if _, _, err := noQ.SQL(nil); !errors.Is(err, ErrNilOperand) {
			t.Errorf("noQ.SQL(nil) err = %v, want ErrNilOperand", err)
		}
		_ = nilDB.WithHooks(nil)
		_ = nilDB.WithRenderMapping(RenderMapping{})
	})
}
