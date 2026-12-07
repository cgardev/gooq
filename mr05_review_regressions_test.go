package gooq

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestMR05Review_NonWritableWriteTargetsRejected(t *testing.T) {
	t.Parallel()

	derived := Select1(Book.Price).From(Book).AsTable("author")
	cte := AsCTE("author", Select1(Book.Price).From(Book))
	cteDef := NameCTE("author")

	for name, tbl := range map[string]Table{
		"derived": derived,
		"cte":     cte,
		"cteDef":  cteDef,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := InsertInto(tbl).Columns(Book.Title).Values("x").SQL(); !errors.Is(err, ErrNonWritableTable) {
				t.Fatalf("InsertInto(%s): got %v, want ErrNonWritableTable", name, err)
			}
			if _, _, err := Update(tbl).Set(Book.Title.Set("x")).SQL(); !errors.Is(err, ErrNonWritableTable) {
				t.Fatalf("Update(%s): got %v, want ErrNonWritableTable", name, err)
			}
			if _, _, err := DeleteFrom(tbl).SQL(); !errors.Is(err, ErrNonWritableTable) {
				t.Fatalf("DeleteFrom(%s): got %v, want ErrNonWritableTable", name, err)
			}
			if _, _, err := Truncate(tbl).SQL(); !errors.Is(err, ErrNonWritableTable) {
				t.Fatalf("Truncate(%s): got %v, want ErrNonWritableTable", name, err)
			}
			if _, _, err := Truncate(tbl).SQLFor(SQLite()); !errors.Is(err, ErrNonWritableTable) {
				t.Fatalf("Truncate(%s) SQLite: got %v, want ErrNonWritableTable", name, err)
			}
			if _, _, err := MergeInto(tbl).UsingTable(Book).On(True()).WhenMatchedThenDelete().SQL(); !errors.Is(err, ErrNonWritableTable) {
				t.Fatalf("MergeInto(%s): got %v, want ErrNonWritableTable", name, err)
			}
		})
	}
}

func TestMR05Review_UpdateFromAndDeleteUsingRenderFullSource(t *testing.T) {
	t.Parallel()

	d := Select2(Book.ID, Book.Price).From(Book).Where(Book.Price.GT(10.0)).AsTable("pricing")
	updSQL, updArgs, err := Update(Book).
		Set(Book.Price.SetField(d.Field(Book.Price))).
		From(d).
		Where(Book.ID.EQField(d.Field(Book.ID))).
		SQL()
	if err != nil {
		t.Fatalf("Update From derived err: %v", err)
	}
	wantUpd := `UPDATE "book" SET "price" = "pricing"."price" FROM (SELECT "book"."id", "book"."price" FROM "book" WHERE "book"."price" > $1) AS "pricing" WHERE "book"."id" = "pricing"."id"`
	if updSQL != wantUpd || !reflect.DeepEqual(updArgs, []any{10.0}) {
		t.Fatalf("Update From derived:\n got: %s (%v)\nwant: %s", updSQL, updArgs, wantUpd)
	}

	c := AsCTE("c", Select1(Book.ID).From(Book))
	a := c.As("a")
	delSQL, _, err := With(c).
		DeleteFrom(Book).
		UsingTable(a).
		Where(Book.ID.EQField(a.Field(Book.ID))).
		SQL()
	if err != nil {
		t.Fatalf("Delete Using aliased CTE err: %v", err)
	}
	wantDel := `WITH "c" AS (SELECT "book"."id" FROM "book") DELETE FROM "book" USING "c" "a" WHERE "book"."id" = "a"."id"`
	if delSQL != wantDel {
		t.Fatalf("Delete Using aliased CTE:\n got: %s\nwant: %s", delSQL, wantDel)
	}
}

func TestMR05Review_CTEAndDerivedPreserveValueBinder(t *testing.T) {
	t.Parallel()

	conv := ConverterFuncs[float64, int64]{
		FromFunc: func(dollars float64) (int64, error) { return int64(math.Round(dollars * 100)), nil },
		ToFunc:   func(cents int64) (float64, error) { return float64(cents) / 100.0, nil },
	}
	priceCents := ConvertedField[float64, int64](Book.Price, conv)
	d := Select1(priceCents).From(Book).AsTable("d")
	dPrice := d.Field(priceCents)

	// Predicate EQ, In, Between, Row2, and OrderBy1/Seek must all bind 39.99 (not 3999).
	_, args, err := Select1(dPrice).
		From(d).
		Where(dPrice.EQ(3999)).
		And(dPrice.In(1000, 2000)).
		And(dPrice.Between(500, 5000)).
		And(Row2(dPrice, dPrice).GT(1500, 2500)).
		OrderBy1(Asc(dPrice)).
		Seek(3999).
		SQL()
	if err != nil {
		t.Fatalf("derived converted field err: %v", err)
	}
	want := []any{39.99, 10.0, 20.0, 5.0, 50.0, 15.0, 25.0, 39.99}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("derived converter args = %v, want %v", args, want)
	}

	// Requalified ArrayField preserves PG array literal encoding.
	tags := NewArrayField[string](NewTable("book"), "tags")
	cte := AsCTE("c", Select1(tags).From(Book))
	cTags := cte.Field(tags)
	arrSQL, arrArgs, err := With(cte).
		Select1(cTags).
		From(cte).
		Where(cTags.EQ([]string{"go", "sql"})).
		SQL()
	if err != nil {
		t.Fatalf("CTE array EQ err: %v", err)
	}
	if !strings.Contains(arrSQL, `ARRAY[CAST($1 AS TEXT), CAST($2 AS TEXT)]`) || !reflect.DeepEqual(arrArgs, []any{"go", "sql"}) {
		t.Fatalf("CTE array EQ = %q args=%v", arrSQL, arrArgs)
	}
}

func TestMR05Review_SeekAcrossNullBoundary(t *testing.T) {
	t.Parallel()

	// ASC NULLS LAST: Seek(1) must include NULL rows (id > $1 OR id IS NULL).
	s1, args1, err := Select1(Author.ID).
		From(Author).
		OrderBy1(Asc(Author.ID).WithNullsLast()).
		Seek(1).
		SQL()
	if err != nil {
		t.Fatalf("Seek NULLS LAST err: %v", err)
	}
	want1 := `SELECT "author"."id" FROM "author" WHERE ("author"."id" > $1 OR "author"."id" IS NULL) ORDER BY "author"."id" ASC NULLS LAST`
	if s1 != want1 || !reflect.DeepEqual(args1, []any{int64(1)}) {
		t.Fatalf("Seek NULLS LAST:\n got: %s (%v)\nwant: %s", s1, args1, want1)
	}

	// ASC NULLS FIRST + SeekBefore(1) flips to DESC NULLS LAST -> (id < $1 OR id IS NULL).
	s2, _, err := Select1(Author.ID).
		From(Author).
		OrderBy1(Asc(Author.ID).WithNullsFirst()).
		SeekBefore(1).
		SQL()
	if err != nil {
		t.Fatalf("SeekBefore NULLS FIRST err: %v", err)
	}
	want2 := `SELECT "author"."id" FROM "author" WHERE ("author"."id" < $1 OR "author"."id" IS NULL) ORDER BY "author"."id" ASC NULLS FIRST`
	if s2 != want2 {
		t.Fatalf("SeekBefore NULLS FIRST:\n got: %s\nwant: %s", s2, want2)
	}

	// Seeking past a NULL cursor with sql.Null[int64]{Valid: false}.
	nullID := NewField[sql.Null[int64]](NewTable("author"), "id")
	sNullFirst, _, err := Select1(nullID).
		From(Author).
		OrderBy1(Asc(nullID).WithNullsFirst()).
		Seek(sql.Null[int64]{}).
		SQL()
	if err != nil {
		t.Fatalf("Seek NULL cursor FIRST err: %v", err)
	}
	if !strings.Contains(sNullFirst, `WHERE "author"."id" IS NOT NULL`) {
		t.Fatalf("expected IS NOT NULL for Seek(NULL) with NULLS FIRST, got %s", sNullFirst)
	}

	sNullLast, _, err := Select1(nullID).
		From(Author).
		OrderBy1(Asc(nullID).WithNullsLast()).
		Seek(sql.Null[int64]{}).
		SQL()
	if err != nil {
		t.Fatalf("Seek NULL cursor LAST err: %v", err)
	}
	if !strings.Contains(sNullLast, `WHERE 1 = 0`) {
		t.Fatalf("expected 1 = 0 for Seek(NULL) with NULLS LAST, got %s", sNullLast)
	}
}

func TestMR05Review_SemiJoinBeforeFullJoin(t *testing.T) {
	t.Parallel()

	extra := Author.As("extra")
	q, _, err := Select2(Book.ID, extra.ID).
		From(Book).
		LeftSemiJoin(Author).On(Author.ID.EQField(Book.AuthorID)).
		FullJoin(extra).On(False()).
		SQL()
	if err != nil {
		t.Fatalf("SemiJoin + FullJoin err: %v", err)
	}
	want := `SELECT "book"."id", "extra"."id" FROM (SELECT * FROM "book" WHERE EXISTS (SELECT 1 FROM "author" WHERE "author"."id" = "book"."author_id")) AS "book" FULL JOIN "author" "extra" ON 1 = 0`
	if q != want {
		t.Fatalf("SemiJoin + FullJoin:\n got: %s\nwant: %s", q, want)
	}
}

func TestMR05Review_SeekWithGroupByAndDistinctOn(t *testing.T) {
	t.Parallel()

	// GROUP BY + aggregate Seek places predicate in HAVING, not WHERE.
	cnt := Count(Star())
	qGrp, args, err := Select2(Book.AuthorID, cnt).
		From(Book).
		GroupBy(Book.AuthorID).
		OrderBy1(Asc(cnt)).
		Seek(1).
		SQL()
	if err != nil {
		t.Fatalf("GroupBy Seek err: %v", err)
	}
	wantGrp := `SELECT "book"."author_id", COUNT(*) FROM "book" GROUP BY "book"."author_id" HAVING COUNT(*) > $1 ORDER BY COUNT(*) ASC`
	if qGrp != wantGrp || !reflect.DeepEqual(args, []any{int64(1)}) {
		t.Fatalf("GroupBy Seek:\n got: %s (%v)\nwant: %s", qGrp, args, wantGrp)
	}

	// Ungrouped aggregate Seek (including aliased and wrapped in COALESCE) also routes to HAVING.
	wrappedAgg := Coalesce(Sum(Book.Price), 0.0).As("total")
	qAgg, _, err := Select1(wrappedAgg).From(Book).OrderBy1(Asc(wrappedAgg)).Seek(10.0).SQL()
	if err != nil || !strings.Contains(qAgg, `HAVING COALESCE(SUM("book"."price"), $2) > $3`) {
		t.Fatalf("wrapped aggregate Seek = %q err=%v", qAgg, err)
	}

	// DISTINCT ON + Seek wraps DISTINCT ON before applying the cursor.
	qDO, doArgs, err := Select2(Book.AuthorID, Book.Price).
		DistinctOn(Book.AuthorID).
		From(Book).
		OrderBy2(Asc(Book.AuthorID), Desc(Book.Price)).
		Seek(1, 20.0).
		Limit(5).
		SQL()
	if err != nil {
		t.Fatalf("DistinctOn Seek err: %v", err)
	}
	if !strings.Contains(qDO, `FROM (SELECT DISTINCT ON ("book"."author_id")`) ||
		!strings.Contains(qDO, `) AS "__gooq_d" WHERE `) ||
		!reflect.DeepEqual(doArgs, []any{int64(1), int64(1), 20.0}) {
		t.Fatalf("DistinctOn Seek = %q args=%v", qDO, doArgs)
	}
}

func TestMR05Review_LeadingWithHoistedAcrossUnionAll(t *testing.T) {
	t.Parallel()

	c := AsCTE("c", Select1(Book.ID).From(Book))
	q := With(c).
		Select1(c.Field(Book.ID)).From(c).
		UnionAll(Select1(c.Field(Book.ID)).From(c))

	pgSQL, _, err := q.SQLFor(Postgres())
	if err != nil {
		t.Fatalf("With UnionAll PG err: %v", err)
	}
	want := `WITH "c" AS (SELECT "book"."id" FROM "book") SELECT "c"."id" FROM "c" UNION ALL SELECT "c"."id" FROM "c"`
	if pgSQL != want {
		t.Fatalf("With UnionAll PG:\n got: %s\nwant: %s", pgSQL, want)
	}
	sqliteSQL, _, err := q.SQLFor(SQLite())
	if err != nil || sqliteSQL != want {
		t.Fatalf("With UnionAll SQLite:\n got: %s err=%v\nwant: %s", sqliteSQL, err, want)
	}
}

func TestMR05Review_OnKeyDisambiguationAndTypedNil(t *testing.T) {
	t.Parallel()

	fk := ForeignKeyMeta{
		Name:       "book_author_id_fkey",
		Columns:    []string{"author_id"},
		RefTable:   "author",
		RefColumns: []string{"id"},
	}

	// Ambiguous chain without fk.Table must fail instead of joining wrong relation.
	extra := Book.As("extra")
	if _, _, err := Select1(Book.ID).From(Book).CrossJoin(extra).Join(Author).OnKey(fk).SQL(); !errors.Is(err, ErrInvalidForeignKey) {
		t.Fatalf("ambiguous OnKey: got %v, want ErrInvalidForeignKey", err)
	}

	// With fk.Table set on an unambiguous chain (Book + non-book extra -> Author), resolves Book cleanly.
	otherTbl := NewTable("other")
	fkWithTable := fk
	fkWithTable.Table = "book"
	qDisambig, _, err := Select1(Book.ID).From(Book).CrossJoin(otherTbl).Join(Author).OnKey(fkWithTable).SQL()
	if err != nil {
		t.Fatalf("disambiguated OnKey err: %v", err)
	}
	if !strings.Contains(qDisambig, `JOIN "author" ON "book"."author_id" = "author"."id"`) {
		t.Fatalf("disambiguated OnKey = %s", qDisambig)
	}

	// Typed-nil table must NOT panic in OnKey; must surface ErrNilTable.
	var missing *TableImpl
	if _, _, err := Select1(Book.ID).From(Book).Join(missing).OnKey(fk).SQL(); !errors.Is(err, ErrNilTable) {
		t.Fatalf("typed-nil OnKey: got %v, want ErrNilTable", err)
	}
}

func TestMR05Review_ExplicitDialectPreservedThroughReturningAndExplain(t *testing.T) {
	t.Parallel()

	pgDB := New(&recordingQuerier{}, Postgres())

	// Merge explicitly bound to SQLite must STILL fail with ErrMergeUnsupported on a Postgres *DB.
	m := MergeInto(Book).UsingTable(Book.As("s")).On(Book.ID.EQField(Book.As("s").ID)).
		WhenMatchedThenDelete().
		Using(SQLite()).
		Returning1(Book.ID)
	if _, err := m.Fetch(context.Background(), pgDB); !errors.Is(err, ErrMergeUnsupported) {
		t.Fatalf("Merge.Using(SQLite).Returning1 on PG DB: got %v, want ErrMergeUnsupported", err)
	}

	// ExplainAnalyze of a SQLite-explicit query must STILL fail with ErrExplainOptionUnsupported on a Postgres *DB.
	q := Select1(Book.ID).From(Book).Using(SQLite())
	if _, err := ExplainAnalyze(q).FetchPlan(context.Background(), pgDB); !errors.Is(err, ErrExplainOptionUnsupported) {
		t.Fatalf("ExplainAnalyze(q.Using(SQLite)) on PG DB: got %v, want ErrExplainOptionUnsupported", err)
	}
}

func TestMR05Review_WithTiesRequiresOrderByAndRow34TupleRowOps(t *testing.T) {
	t.Parallel()

	// Simple query WithTies without ORDER BY -> ErrWithTiesRequiresOrderBy.
	if _, _, err := Select1(Book.ID).From(Book).Limit(1).WithTies().SQL(); !errors.Is(err, ErrWithTiesRequiresOrderBy) {
		t.Fatalf("simple WithTies without ORDER BY: got %v, want ErrWithTiesRequiresOrderBy", err)
	}
	// Compound query WithTies without ORDER BY -> ErrWithTiesRequiresOrderBy.
	q1 := Select1(Book.ID).From(Book)
	if _, _, err := q1.Union(q1).Limit(1).WithTies().SQL(); !errors.Is(err, ErrWithTiesRequiresOrderBy) {
		t.Fatalf("compound WithTies without ORDER BY: got %v, want ErrWithTiesRequiresOrderBy", err)
	}

	// RowTuple3 and RowTuple4 *Row methods compile and render cleanly.
	r3 := Row3(Book.ID, Book.AuthorID, Book.Title)
	if _, _, err := Select1(Book.ID).From(Book).
		Where(r3.EQRow(r3)).And(r3.NERow(r3)).And(r3.GTRow(r3)).And(r3.GERow(r3)).And(r3.LTRow(r3)).And(r3.LERow(r3)).
		SQL(); err != nil {
		t.Fatalf("Row3 *Row err: %v", err)
	}
	r4 := Row4(Book.ID, Book.AuthorID, Book.Title, Book.Price)
	if _, _, err := Select1(Book.ID).From(Book).
		Where(r4.EQRow(r4)).And(r4.NERow(r4)).And(r4.GTRow(r4)).And(r4.GERow(r4)).And(r4.LTRow(r4)).And(r4.LERow(r4)).
		SQL(); err != nil {
		t.Fatalf("Row4 *Row err: %v", err)
	}
}
