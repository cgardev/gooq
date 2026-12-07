package gooq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"math"
	"reflect"
	"testing"
)

func TestTruncate(t *testing.T) {
	t.Parallel()

	base := Truncate(Book)

	sqlStr, args, err := base.SQL()
	if err != nil {
		t.Fatalf("Truncate SQL error: %v", err)
	}
	if want := `TRUNCATE TABLE "book"`; sqlStr != want || len(args) != 0 {
		t.Fatalf("got %q (%v), want %q", sqlStr, args, want)
	}

	pgFull := base.RestartIdentity().Cascade()
	sqlStr, _, err = pgFull.SQL()
	if err != nil {
		t.Fatalf("pgFull SQL error: %v", err)
	}
	if want := `TRUNCATE TABLE "book" RESTART IDENTITY CASCADE`; sqlStr != want {
		t.Fatalf("got %q, want %q", sqlStr, want)
	}

	// Copy-on-write check: base must remain unchanged.
	baseSQL, _, err := base.SQL()
	if err != nil || baseSQL != `TRUNCATE TABLE "book"` {
		t.Fatalf("base mutated: %q, err=%v", baseSQL, err)
	}

	pgCont := base.ContinueIdentity().Restrict()
	sqlStr, _, err = pgCont.SQL()
	if err != nil {
		t.Fatalf("pgCont SQL error: %v", err)
	}
	if want := `TRUNCATE TABLE "book" CONTINUE IDENTITY RESTRICT`; sqlStr != want {
		t.Fatalf("got %q, want %q", sqlStr, want)
	}

	// SQLite plain -> DELETE FROM.
	sqlStr, _, err = base.Using(SQLite()).SQL()
	if err != nil {
		t.Fatalf("SQLite Truncate error: %v", err)
	}
	if want := `DELETE FROM "book"`; sqlStr != want {
		t.Fatalf("got %q, want %q", sqlStr, want)
	}

	// SQLite with PG-only options -> ErrTruncateOptionUnsupported.
	if _, _, err := base.Cascade().SQLFor(SQLite()); !errors.Is(err, ErrTruncateOptionUnsupported) {
		t.Fatalf("got %v, want ErrTruncateOptionUnsupported", err)
	}
	if _, _, err := base.RestartIdentity().SQLFor(SQLite()); !errors.Is(err, ErrTruncateOptionUnsupported) {
		t.Fatalf("got %v, want ErrTruncateOptionUnsupported", err)
	}

	// Nil and zero-value guards.
	if _, _, err := Truncate(nil).SQL(); !errors.Is(err, ErrNilTable) {
		t.Fatalf("nil table: got %v, want ErrNilTable", err)
	}
	var zero TruncateStep
	if _, _, err := zero.SQL(); !errors.Is(err, ErrNilTable) {
		t.Fatalf("zero TruncateStep: got %v, want ErrNilTable", err)
	}
	if _, err := base.Execute(context.Background(), nil); !errors.Is(err, ErrNilDB) {
		t.Fatalf("nil DB: got %v, want ErrNilDB", err)
	}

	// RenderMapping via *DB.
	rec := &recordingQuerier{}
	mappedDB := New(rec, Postgres(), WithRenderMapping(RenderMapping{
		Tables: map[string]string{"book": "tenant_book"},
	}))
	if _, err := base.Using(nil).Execute(context.Background(), mappedDB); err != nil {
		t.Fatalf("mapped Execute error: %v", err)
	}
	if want := `TRUNCATE TABLE "tenant_book"`; rec.lastExecSQL != want {
		t.Fatalf("mapped SQL = %q, want %q", rec.lastExecSQL, want)
	}
}

type recordingQuerier struct {
	lastExecSQL  string
	lastExecArgs []any
}

func (r *recordingQuerier) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errors.New("not implemented")
}

func (r *recordingQuerier) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	r.lastExecSQL = query
	r.lastExecArgs = args
	return nil, nil
}

func TestExplain(t *testing.T) {
	t.Parallel()

	inner := Select1(Book.ID).From(Book).Where(Book.Title.EQ("Go"))

	base := Explain(inner)
	sqlStr, args, err := base.SQL()
	if err != nil {
		t.Fatalf("Explain SQL error: %v", err)
	}
	if want := `EXPLAIN SELECT "book"."id" FROM "book" WHERE "book"."title" = $1`; sqlStr != want {
		t.Fatalf("got %q, want %q", sqlStr, want)
	}
	if !reflect.DeepEqual(args, []any{"Go"}) {
		t.Fatalf("args = %v, want [Go]", args)
	}

	full := ExplainAnalyze(inner).Buffers().Costs(false).Format(ExplainJSON)
	sqlStr, args, err = full.SQL()
	if err != nil {
		t.Fatalf("full Explain SQL error: %v", err)
	}
	wantFull := `EXPLAIN (ANALYZE, BUFFERS, COSTS false, FORMAT JSON) SELECT "book"."id" FROM "book" WHERE "book"."title" = $1`
	if sqlStr != wantFull || !reflect.DeepEqual(args, []any{"Go"}) {
		t.Fatalf("got %q (%v), want %q", sqlStr, args, wantFull)
	}

	// Copy-on-write check on base.
	if s, _, err := base.Costs(true).Format(ExplainYAML).SQL(); err != nil ||
		s != `EXPLAIN (COSTS true, FORMAT YAML) SELECT "book"."id" FROM "book" WHERE "book"."title" = $1` {
		t.Fatalf("Costs(true)/YAML = %q, err=%v", s, err)
	}
	if s, _, err := base.SQL(); err != nil || s != `EXPLAIN SELECT "book"."id" FROM "book" WHERE "book"."title" = $1` {
		t.Fatalf("base mutated: %q, err=%v", s, err)
	}

	// Dialect inheritance from inner statement.
	sqliteInner := inner.Using(SQLite())
	sqlStr, args, err = Explain(sqliteInner).SQL()
	if err != nil {
		t.Fatalf("SQLite Explain error: %v", err)
	}
	if want := `EXPLAIN QUERY PLAN SELECT "book"."id" FROM "book" WHERE "book"."title" = ?`; sqlStr != want {
		t.Fatalf("got %q, want %q", sqlStr, want)
	}
	if !reflect.DeepEqual(args, []any{"Go"}) {
		t.Fatalf("args = %v, want [Go]", args)
	}

	// SQLite rejects PG-only options.
	for name, step := range map[string]ExplainStep{
		"analyze": base.Analyze(),
		"buffers": base.Buffers(),
		"costs":   base.Costs(false),
		"json":    base.Format(ExplainJSON),
	} {
		if _, _, err := step.SQLFor(SQLite()); !errors.Is(err, ErrExplainOptionUnsupported) {
			t.Fatalf("SQLite %s: got %v, want ErrExplainOptionUnsupported", name, err)
		}
	}
	// ExplainText on SQLite is allowed.
	if _, _, err := base.Format(ExplainText).SQLFor(SQLite()); err != nil {
		t.Fatalf("SQLite ExplainText error: %v", err)
	}
	// Invalid format on PG fails.
	if _, _, err := base.Format("INVALID").SQL(); !errors.Is(err, ErrExplainOptionUnsupported) {
		t.Fatalf("invalid format: got %v, want ErrExplainOptionUnsupported", err)
	}

	// SQLInlined works through Explain.
	inlined, err := SQLInlined(base)
	if err != nil {
		t.Fatalf("SQLInlined(Explain) error: %v", err)
	}
	if want := `EXPLAIN SELECT "book"."id" FROM "book" WHERE "book"."title" = 'Go'`; inlined != want {
		t.Fatalf("inlined = %q, want %q", inlined, want)
	}

	// Nil & zero-value guards.
	if _, _, err := Explain(nil).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("nil stmt: got %v, want ErrNilOperand", err)
	}
	var zero ExplainStep
	if _, _, err := zero.SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("zero ExplainStep: got %v, want ErrNilOperand", err)
	}
	if _, err := base.FetchPlan(context.Background(), nil); !errors.Is(err, ErrNilDB) {
		t.Fatalf("nil DB FetchPlan: got %v, want ErrNilDB", err)
	}
}

func TestMergeInto(t *testing.T) {
	t.Parallel()

	target := Book.As("t")
	src := Book.As("s")

	base := MergeInto(target).
		UsingTable(src).
		On(target.ID.EQField(src.ID))

	// Empty MERGE fails with ErrEmptyMerge.
	if _, _, err := base.SQL(); !errors.Is(err, ErrEmptyMerge) {
		t.Fatalf("empty merge: got %v, want ErrEmptyMerge", err)
	}

	full := base.
		WhenMatchedAndThenDelete(src.Title.EQ("DELETE")).
		WhenMatchedThenUpdate(target.Title.SetField(src.Title), target.Price.SetField(src.Price)).
		WhenNotMatchedThenInsert(target.ID.SetField(src.ID), target.Title.SetField(src.Title)).
		WhenNotMatchedBySourceAndThenUpdate(target.Price.GT(0.0), target.Price.Set(0.0)).
		WhenNotMatchedBySourceThenDelete()

	sqlStr, args, err := full.SQL()
	if err != nil {
		t.Fatalf("full MERGE SQL error: %v", err)
	}
	wantFull := `MERGE INTO "book" "t" USING "book" "s" ON "t"."id" = "s"."id"` +
		` WHEN MATCHED AND "s"."title" = $1 THEN DELETE` +
		` WHEN MATCHED THEN UPDATE SET "title" = "s"."title", "price" = "s"."price"` +
		` WHEN NOT MATCHED THEN INSERT ("id", "title") VALUES ("s"."id", "s"."title")` +
		` WHEN NOT MATCHED BY SOURCE AND "t"."price" > $2 THEN UPDATE SET "price" = $3` +
		` WHEN NOT MATCHED BY SOURCE THEN DELETE`
	if sqlStr != wantFull {
		t.Fatalf("got:\n  %s\nwant:\n  %s", sqlStr, wantFull)
	}
	if !reflect.DeepEqual(args, []any{"DELETE", 0.0, 0.0}) {
		t.Fatalf("args = %v, want [DELETE 0 0]", args)
	}

	// Copy-on-write check: base still has no WHEN clauses.
	if _, _, err := base.SQL(); !errors.Is(err, ErrEmptyMerge) {
		t.Fatalf("base mutated: %v", err)
	}

	// SQLite returns ErrMergeUnsupported.
	if _, _, err := full.Using(SQLite()).SQL(); !errors.Is(err, ErrMergeUnsupported) {
		t.Fatalf("SQLite MERGE: got %v, want ErrMergeUnsupported", err)
	}
}

func TestMergeVariantsAndReturning(t *testing.T) {
	t.Parallel()

	sub := Select2(Book.ID, Book.Title).From(Book).Where(Book.Price.GT(10.0))
	s := AsTable(sub, "src")
	sID := s.Field(Book.ID)
	sTitle := s.Field(Book.Title)

	centsConv := ConverterFuncs[float64, int64]{
		FromFunc: func(dollars float64) (int64, error) { return int64(math.Round(dollars * 100)), nil },
		ToFunc:   func(cents int64) (float64, error) { return float64(cents) / 100.0, nil },
	}
	priceCents := ConvertedField[float64, int64](Book.Price, centsConv)

	stmt := MergeInto(Book).
		UsingQuery(sub, "src").
		On(Book.ID.EQField(sID)).
		WhenMatchedAndThenUpdate(Book.Title.NEField(sTitle), Book.Title.SetField(sTitle)).
		WhenMatchedThenDelete().
		WhenMatchedAndThenDoNothing(Book.Price.EQ(0.0)).
		WhenMatchedThenDoNothing().
		WhenNotMatchedAndThenInsert(sTitle.NE(""), Book.Title.SetField(sTitle)).
		WhenNotMatchedThenInsertValues([]AnyField{Book.ID, Book.Title, priceCents}, sID, "fixed", int64(2500)).
		WhenNotMatchedAndThenInsertValues(sID.GT(0), []AnyField{Book.ID}, sID).
		WhenNotMatchedAndThenDoNothing(sID.LT(0)).
		WhenNotMatchedThenDoNothing().
		WhenNotMatchedBySourceThenUpdate(Book.Title.Set("stale")).
		WhenNotMatchedBySourceAndThenDelete(Book.Price.LT(0.0)).
		WhenNotMatchedBySourceAndThenDoNothing(Book.Price.EQ(1.0)).
		WhenNotMatchedBySourceThenDoNothing().
		Returning2(MergeAction(), Book.ID)

	sqlStr, args, err := stmt.SQL()
	if err != nil {
		t.Fatalf("MERGE RETURNING SQL error: %v", err)
	}
	wantPrefix := `MERGE INTO "book" USING (SELECT "book"."id", "book"."title" FROM "book" WHERE "book"."price" > $1) AS "src" ON "book"."id" = "src"."id"`
	if len(sqlStr) < len(wantPrefix) || sqlStr[:len(wantPrefix)] != wantPrefix {
		t.Fatalf("unexpected prefix:\n  %s", sqlStr)
	}
	wantSuffix := ` RETURNING merge_action(), "book"."id"`
	if sqlStr[len(sqlStr)-len(wantSuffix):] != wantSuffix {
		t.Fatalf("unexpected suffix:\n  %s", sqlStr)
	}
	// Verify converted value (2500 cents -> 25.0) is bound cleanly.
	foundConverted := false
	for _, a := range args {
		if v, ok := a.(float64); ok && v == 25.0 {
			foundConverted = true
		}
	}
	if !foundConverted {
		t.Fatalf("expected converted price 25.0 in args %v", args)
	}

	// CTE + MERGE + Returning*.
	cte := AsCTE("incoming", sub)
	cteMerge := With(cte).
		MergeInto(Book).
		UsingTable(cte).
		On(Book.ID.EQField(cte.Field(Book.ID))).
		WhenMatchedThenDoNothing()

	cteSQL, _, err := cteMerge.Returning().SQL()
	if err != nil {
		t.Fatalf("CTE MERGE RETURNING * error: %v", err)
	}
	wantCTE := `WITH "incoming" AS (SELECT "book"."id", "book"."title" FROM "book" WHERE "book"."price" > $1) MERGE INTO "book" USING "incoming" ON "book"."id" = "incoming"."id" WHEN MATCHED THEN DO NOTHING RETURNING *`
	if cteSQL != wantCTE {
		t.Fatalf("got:\n  %s\nwant:\n  %s", cteSQL, wantCTE)
	}

	// Smoke-check Returning1..6 compile and render.
	if _, _, err := cteMerge.Returning1(MergeAction()).SQL(); err != nil {
		t.Fatalf("Returning1: %v", err)
	}
	if _, _, err := cteMerge.Returning3(MergeAction(), Book.ID, Book.Title).SQL(); err != nil {
		t.Fatalf("Returning3: %v", err)
	}
	if _, _, err := cteMerge.Returning4(MergeAction(), Book.ID, Book.Title, Book.Price).SQL(); err != nil {
		t.Fatalf("Returning4: %v", err)
	}
	if _, _, err := cteMerge.Returning5(MergeAction(), Book.ID, Book.Title, Book.Price, Book.AuthorID).SQL(); err != nil {
		t.Fatalf("Returning5: %v", err)
	}
	if _, _, err := cteMerge.Returning6(MergeAction(), Book.ID, Book.Title, Book.Price, Book.AuthorID, Book.ID).SQL(); err != nil {
		t.Fatalf("Returning6: %v", err)
	}
}

func TestMergeErrorGuards(t *testing.T) {
	t.Parallel()

	target := Book.As("t")
	src := Book.As("s")
	valid := MergeInto(target).UsingTable(src).On(target.ID.EQField(src.ID))

	cases := []struct {
		name string
		stmt Statement
		want error
	}{
		{"nil target", MergeInto(nil).UsingTable(src).On(target.ID.EQField(src.ID)).WhenMatchedThenDelete(), ErrNilTable},
		{"nil source", MergeInto(target).UsingTable(nil).On(target.ID.EQField(src.ID)).WhenMatchedThenDelete(), ErrNilTable},
		{"nil on", MergeInto(target).UsingTable(src).On(nil).WhenMatchedThenDelete(), ErrNilOperand},
		{"empty update", valid.WhenMatchedThenUpdate(), ErrInvalidAssignment},
		{"nil update assign", valid.WhenMatchedThenUpdate(nil), ErrInvalidAssignment},
		{"nil cond update", valid.WhenMatchedAndThenUpdate(nil, target.Title.Set("a")), ErrNilOperand},
		{"nil cond delete", valid.WhenMatchedAndThenDelete(nil), ErrNilOperand},
		{"empty insert assign", valid.WhenNotMatchedThenInsert(), ErrInvalidAssignment},
		{"nil insert assign", valid.WhenNotMatchedThenInsert(nil), ErrInvalidAssignment},
		{"nil cond insert", valid.WhenNotMatchedAndThenInsert(nil, target.Title.Set("a")), ErrNilOperand},
		{"empty insert values", valid.WhenNotMatchedThenInsertValues(nil), ErrEmptyInsert},
		{"mismatch insert values", valid.WhenNotMatchedThenInsertValues([]AnyField{target.ID}, int64(1), int64(2)), ErrColumnValueMismatch},
		{"nil cond insert values", valid.WhenNotMatchedAndThenInsertValues(nil, []AnyField{target.ID}, int64(1)), ErrNilOperand},
		{"nil col insert values", valid.WhenNotMatchedThenInsertValues([]AnyField{nil}, int64(1)), ErrNilOperand},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := tc.stmt.SQL(); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}

	// Execute with mock querier & nil querier.
	rec := &recordingQuerier{}
	if _, err := valid.WhenMatchedThenDelete().Execute(context.Background(), rec); err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if rec.lastExecSQL == "" {
		t.Fatal("expected SQL to be recorded")
	}
	if _, err := valid.WhenMatchedThenDelete().Execute(context.Background(), nil); !errors.Is(err, ErrNilDB) {
		t.Fatalf("nil DB Execute: got %v, want ErrNilDB", err)
	}
}

func TestExplainFetchPlan(t *testing.T) {
	db := openFakeDB()
	defer db.Close()

	inner := Select1(Book.ID).From(Book).Where(Book.Title.EQ("Go"))

	// PostgreSQL 1-column QUERY PLAN output.
	queueRows(
		[]string{"QUERY PLAN"},
		[]driver.Value{"Seq Scan on book  (cost=0.00..1.05 rows=1 width=8)"},
		[]driver.Value{"  Filter: (title = $1)"},
	)
	pgPlan, err := Explain(inner).FetchPlan(context.Background(), db)
	if err != nil {
		t.Fatalf("PG FetchPlan error: %v", err)
	}
	wantPG := []string{
		"Seq Scan on book  (cost=0.00..1.05 rows=1 width=8)",
		"  Filter: (title = $1)",
	}
	if !reflect.DeepEqual(pgPlan, wantPG) {
		t.Fatalf("PG plan = %v, want %v", pgPlan, wantPG)
	}

	// SQLite 4-column EXPLAIN QUERY PLAN output (extracts "detail").
	queueRows(
		[]string{"id", "parent", "notused", "detail"},
		[]driver.Value{int64(2), int64(0), int64(0), "SCAN book"},
	)
	sqlitePlan, err := Explain(inner).FetchPlan(context.Background(), New(db, SQLite()))
	if err != nil {
		t.Fatalf("SQLite FetchPlan error: %v", err)
	}
	if !reflect.DeepEqual(sqlitePlan, []string{"SCAN book"}) {
		t.Fatalf("SQLite plan = %v, want [SCAN book]", sqlitePlan)
	}

	// Query error propagation.
	rec := &recordingQuerier{}
	if _, err := Explain(inner).FetchPlan(context.Background(), rec); err == nil {
		t.Fatal("expected query error from recordingQuerier")
	}

	// Render error propagation before querying.
	if _, err := Explain(inner).Analyze().FetchPlan(context.Background(), New(db, SQLite())); !errors.Is(err, ErrExplainOptionUnsupported) {
		t.Fatalf("got %v, want ErrExplainOptionUnsupported", err)
	}
}
