package gooq

import (
	"errors"
	"testing"
)

func TestAggregateField_FilterWhereAndOver(t *testing.T) {
	base := Count(Book.ID)
	filtered := base.FilterWhere(Book.Price.GT(10))
	filtered2 := filtered.FilterWhere(Book.Title.Like("Go%"))

	// Copy-on-write: base and filtered must stay untouched.
	assertSQL(t, Postgres(), base, `COUNT("book"."id")`)
	sql1, args1 := renderNode(Postgres(), filtered)
	if sql1 != `COUNT("book"."id") FILTER (WHERE "book"."price" > $1)` || len(args1) != 1 {
		t.Fatalf("filtered = %q %v", sql1, args1)
	}
	sql2, args2 := renderNode(SQLite(), filtered2)
	if sql2 != `COUNT("book"."id") FILTER (WHERE ("book"."price" > ? AND "book"."title" LIKE ?))` || len(args2) != 2 {
		t.Fatalf("filtered2 = %q %v", sql2, args2)
	}

	// AggregateField.Over(), OverWindow(), OverName().
	overExpr := Sum(Book.Price).FilterWhere(Book.Price.GT(0)).Over().
		PartitionBy(Book.AuthorID).
		OrderBy(Book.ID.Asc()).
		RowsBetween(UnboundedPreceding(), CurrentRow()).
		End()
	gotOver, argsOver := renderNode(Postgres(), overExpr)
	wantOver := `SUM("book"."price") FILTER (WHERE "book"."price" > $1) OVER (PARTITION BY "book"."author_id" ORDER BY "book"."id" ASC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW)`
	if gotOver != wantOver || len(argsOver) != 1 {
		t.Fatalf("overExpr:\n got: %s (args=%v)\nwant: %s", gotOver, argsOver, wantOver)
	}

	w := NewWindow().PartitionBy(Book.AuthorID).OrderBy(Book.Price.Desc())
	gotWin, _ := renderNode(Postgres(), Avg(Book.Price).OverWindow(w))
	if gotWin != `AVG("book"."price") OVER (PARTITION BY "book"."author_id" ORDER BY "book"."price" DESC)` {
		t.Fatalf("OverWindow got %s", gotWin)
	}

	gotNamed, _ := renderNode(Postgres(), Max(Book.Price).OverName("by_author"))
	if gotNamed != `MAX("book"."price") OVER "by_author"` {
		t.Fatalf("OverName got %s", gotNamed)
	}

	// Nil and invalid guards.
	for _, f := range []node{
		Count(nil),
		CountDistinct(nil),
		Sum[float64](nil),
		Avg[float64](nil),
		Min[float64](nil),
		Max[float64](nil),
		CountStar().FilterWhere(nil),
	} {
		b := newBuilder(Postgres())
		f.render(b)
		if _, _, err := b.result(); !errors.Is(err, ErrNilOperand) {
			t.Fatalf("expected ErrNilOperand, got %v", err)
		}
	}
	if _, _, err := Select1(CountStar().OverName("  ")).From(Book).SQL(); !errors.Is(err, ErrInvalidWindowName) {
		t.Fatalf("expected ErrInvalidWindowName, got %v", err)
	}
}

func TestStringAggAndWithinGroup(t *testing.T) {
	base := StringAgg(Book.Title, ", ")
	ordered := base.OrderBy(Book.Title.Asc())
	distinctFiltered := ordered.Distinct().FilterWhere(Book.Price.GT(5))

	// Copy-on-write check.
	sBase, argsBase := renderNode(Postgres(), base)
	if sBase != `STRING_AGG("book"."title", $1)` || len(argsBase) != 1 || argsBase[0] != ", " {
		t.Fatalf("base = %q %v", sBase, argsBase)
	}
	sOrd, _ := renderNode(SQLite(), ordered)
	if sOrd != `STRING_AGG("book"."title", ? ORDER BY "book"."title" ASC)` {
		t.Fatalf("ordered sqlite = %q", sOrd)
	}
	sDF, argsDF := renderNode(Postgres(), distinctFiltered)
	wantDF := `STRING_AGG(DISTINCT "book"."title", $1 ORDER BY "book"."title" ASC) FILTER (WHERE "book"."price" > $2)`
	if sDF != wantDF || len(argsDF) != 2 {
		t.Fatalf("distinctFiltered = %q %v", sDF, argsDF)
	}

	// Nil guards on StringAgg.
	if _, _, err := Select1(StringAgg(nil, ",")).From(Book).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("StringAgg(nil) err = %v", err)
	}
	if _, _, err := Select1(base.OrderBy(nil)).From(Book).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("StringAgg.OrderBy(nil) err = %v", err)
	}

	// WithinGroup on Postgres vs SQLite.
	p50 := WithinGroup[float64]("PERCENTILE_CONT", []AnyField{Val(0.5)}, Book.Price.Asc()).
		FilterWhere(Book.Price.GT(0))
	pgSQL, pgArgs, err := Select1(p50).From(Book).SQLFor(Postgres())
	if err != nil {
		t.Fatalf("WithinGroup Postgres err: %v", err)
	}
	wantPG := `SELECT PERCENTILE_CONT($1) WITHIN GROUP (ORDER BY "book"."price" ASC) FILTER (WHERE "book"."price" > $2) FROM "book"`
	if pgSQL != wantPG || len(pgArgs) != 2 {
		t.Fatalf("WithinGroup PG:\n got: %s %v\nwant: %s", pgSQL, pgArgs, wantPG)
	}
	if _, _, err := Select1(p50).From(Book).SQLFor(SQLite()); !errors.Is(err, ErrWithinGroupUnsupported) {
		t.Fatalf("WithinGroup SQLite: expected ErrWithinGroupUnsupported, got %v", err)
	}

	// WithinGroup invalid arguments.
	for _, wg := range []node{
		WithinGroup[float64]("", nil, Book.Price.Asc()),
		WithinGroup[float64]("PERCENTILE_CONT", []AnyField{Val(0.5)}),
		WithinGroup[float64]("PERCENTILE_CONT", []AnyField{nil}, Book.Price.Asc()),
		WithinGroup[float64]("PERCENTILE_CONT", []AnyField{Val(0.5)}, nil),
	} {
		b := newBuilder(Postgres())
		wg.render(b)
		if _, _, err := b.result(); !errors.Is(err, ErrNilOperand) {
			t.Fatalf("expected ErrNilOperand, got %v", err)
		}
	}
}

func TestWindowFramesSpecNamedWindowAndExtraFunctions(t *testing.T) {
	// Typed frame bounds on OverBuilder and copy-on-write isolation.
	shared := Sum(Book.Price).Over().PartitionBy(Book.AuthorID).OrderBy(Book.ID.Asc())
	b1 := shared.Rows(UnboundedPreceding()).End()
	b2 := shared.Range(Preceding(2)).End()
	b3 := shared.Groups(CurrentRow()).End()
	b4 := shared.RowsBetween(Preceding(1), Following(1)).End()
	b5 := shared.RangeBetween(UnboundedPreceding(), UnboundedFollowing()).End()
	b6 := shared.GroupsBetween(CurrentRow(), Following(2)).End()

	cases := []struct {
		expr node
		want string
	}{
		{shared.End(), `SUM("book"."price") OVER (PARTITION BY "book"."author_id" ORDER BY "book"."id" ASC)`},
		{b1, `SUM("book"."price") OVER (PARTITION BY "book"."author_id" ORDER BY "book"."id" ASC ROWS UNBOUNDED PRECEDING)`},
		{b2, `SUM("book"."price") OVER (PARTITION BY "book"."author_id" ORDER BY "book"."id" ASC RANGE 2 PRECEDING)`},
		{b3, `SUM("book"."price") OVER (PARTITION BY "book"."author_id" ORDER BY "book"."id" ASC GROUPS CURRENT ROW)`},
		{b4, `SUM("book"."price") OVER (PARTITION BY "book"."author_id" ORDER BY "book"."id" ASC ROWS BETWEEN 1 PRECEDING AND 1 FOLLOWING)`},
		{b5, `SUM("book"."price") OVER (PARTITION BY "book"."author_id" ORDER BY "book"."id" ASC RANGE BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING)`},
		{b6, `SUM("book"."price") OVER (PARTITION BY "book"."author_id" ORDER BY "book"."id" ASC GROUPS BETWEEN CURRENT ROW AND 2 FOLLOWING)`},
	}
	for _, tc := range cases {
		got, _ := renderNode(Postgres(), tc.expr)
		if got != tc.want {
			t.Errorf("\n got: %s\nwant: %s", got, tc.want)
		}
	}

	// Invalid frame bounds.
	for _, fb := range []FrameBound{Preceding(-1), Following(-2), {}} {
		if _, _, err := Select1(RowNumber().Over().Rows(fb).End()).From(Book).SQL(); !errors.Is(err, ErrInvalidFrameBound) {
			t.Fatalf("frame bound %+v: expected ErrInvalidFrameBound, got %v", fb, err)
		}
	}

	// WindowSpec methods & named WINDOW clause on SELECT.
	w1 := NewWindow().PartitionBy(Book.AuthorID).OrderBy(Book.Price.Desc()).RowsBetween(UnboundedPreceding(), CurrentRow())
	w2 := NewWindow().OrderBy(Book.ID.Asc()).Rows(UnboundedPreceding()).Range(CurrentRow()).Groups(CurrentRow()).
		RangeBetween(UnboundedPreceding(), CurrentRow()).GroupsBetween(CurrentRow(), Following(1)).Frame("ROWS UNBOUNDED PRECEDING")
	q := Select3(
		Book.Title,
		RowNumber().OverName("by_author").As("rn"),
		Sum(Book.Price).OverName("running").As("total"),
	).
		From(Book).
		Where(Book.Price.GT(0)).
		Window("by_author", w1).
		Window("running", w2).
		OrderBy(Book.ID.Asc())

	gotSQL, gotArgs, err := q.SQL()
	if err != nil {
		t.Fatalf("named WINDOW SQL err: %v", err)
	}
	wantSQL := `SELECT "book"."title", ROW_NUMBER() OVER "by_author" AS "rn", SUM("book"."price") OVER "running" AS "total" FROM "book" WHERE "book"."price" > $1 WINDOW "by_author" AS (PARTITION BY "book"."author_id" ORDER BY "book"."price" DESC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW), "running" AS (ORDER BY "book"."id" ASC ROWS UNBOUNDED PRECEDING) ORDER BY "book"."id" ASC`
	if gotSQL != wantSQL || len(gotArgs) != 1 {
		t.Fatalf("named WINDOW:\n got: %s (args=%v)\nwant: %s", gotSQL, gotArgs, wantSQL)
	}

	// Window after GROUP BY / HAVING.
	qGrp := Select2(Book.AuthorID, Rank().OverName("w")).
		From(Book).
		GroupBy(Book.AuthorID).
		Having(CountStar().GT(1)).
		Window("w", NewWindow().OrderBy(Book.AuthorID.Asc()))
	if _, _, err := qGrp.SQL(); err != nil {
		t.Fatalf("Window after Having err: %v", err)
	}

	// Invalid window name & nil spec operands.
	if _, _, err := Select1(Book.ID).From(Book).Window("", w1).SQL(); !errors.Is(err, ErrInvalidWindowName) {
		t.Fatalf("empty window name err = %v", err)
	}
	if _, _, err := Select1(RowNumber().OverWindow(NewWindow().PartitionBy(nil))).From(Book).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("WindowSpec PartitionBy(nil) err = %v", err)
	}
	if _, _, err := Select1(RowNumber().OverWindow(NewWindow().OrderBy(nil))).From(Book).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("WindowSpec OrderBy(nil) err = %v", err)
	}

	// Extra window functions: LeadWith, LagWith, Ntile, PercentRank, CumeDist, NthValue.
	qExtra := Select6(
		LeadWith(Book.Price, 2, 0.0).OverWindow(w1),
		LagWith(Book.Price, 1, -1.0).OverWindow(w1),
		Ntile(4).OverWindow(w1),
		PercentRank().OverWindow(w1),
		CumeDist().OverWindow(w1),
		NthValue(Book.Title, 2).OverWindow(w1),
	).From(Book)
	extraSQL, extraArgs, err := qExtra.SQL()
	if err != nil {
		t.Fatalf("extra window functions err: %v", err)
	}
	if len(extraArgs) != 6 {
		t.Fatalf("expected 6 bind args, got %d (%v) in %s", len(extraArgs), extraArgs, extraSQL)
	}

	// Nil guards on extra window functions.
	for _, wf := range []node{
		Lead[float64](nil).Over().End(),
		LeadWith[float64](nil, 1, 0).Over().End(),
		LagWith[float64](nil, 1, 0).Over().End(),
		NthValue[string](nil, 1).Over().End(),
		(*OverBuilder[int64])(nil).End(),
	} {
		b := newBuilder(Postgres())
		wf.render(b)
		if _, _, err := b.result(); !errors.Is(err, ErrNilOperand) {
			t.Fatalf("expected ErrNilOperand, got %v", err)
		}
	}
}
