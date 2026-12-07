package gooq

import (
	"errors"
	"testing"
)

func TestRowTuples(t *testing.T) {
	r2 := Row2(Book.Price, Book.ID)
	s2, a2, err := Select1(Book.Title).From(Book).
		Where(r2.GT(10.0, 5)).
		And(r2.In(Record2[float64, int64]{V1: 10.0, V2: 1}, Record2[float64, int64]{V1: 20.0, V2: 2})).
		And(r2.NotIn()).
		And(r2.EQRow(Row2(Book.Price, Book.AuthorID))).
		SQL()
	if err != nil {
		t.Fatalf("Row2 SQL err: %v", err)
	}
	want2 := `SELECT "book"."title" FROM "book" WHERE (((("book"."price", "book"."id") > ($1, $2) AND ("book"."price", "book"."id") IN (($3, $4), ($5, $6))) AND 1 = 1) AND ("book"."price", "book"."id") = ("book"."price", "book"."author_id"))`
	if s2 != want2 || len(a2) != 6 {
		t.Fatalf("Row2:\n got: %s (args=%v)\nwant: %s", s2, a2, want2)
	}

	// Empty In renders 1 = 0.
	emptySQL, _, err := Select1(Book.ID).From(Book).Where(r2.In()).SQL()
	if err != nil || emptySQL != `SELECT "book"."id" FROM "book" WHERE 1 = 0` {
		t.Fatalf("Row2 empty In = %q err=%v", emptySQL, err)
	}

	// Row3 and Row4.
	r3 := Row3(Book.ID, Book.AuthorID, Book.Title)
	if _, _, err := Select1(Book.ID).From(Book).
		Where(r3.EQ(1, 2, "a")).And(r3.NE(1, 2, "b")).And(r3.GT(1, 2, "a")).And(r3.GE(1, 2, "a")).And(r3.LT(9, 9, "z")).And(r3.LE(9, 9, "z")).
		And(r3.In(Record3[int64, int64, string]{V1: 1, V2: 2, V3: "a"})).
		And(r3.NotIn(Record3[int64, int64, string]{V1: 3, V2: 4, V3: "b"})).
		SQL(); err != nil {
		t.Fatalf("Row3 err: %v", err)
	}
	r4 := Row4(Book.ID, Book.AuthorID, Book.Title, Book.Price)
	if _, _, err := Select1(Book.ID).From(Book).
		Where(r4.EQ(1, 2, "a", 1.0)).And(r4.NE(1, 2, "b", 2.0)).And(r4.GT(1, 2, "a", 1.0)).And(r4.GE(1, 2, "a", 1.0)).And(r4.LT(9, 9, "z", 9.0)).And(r4.LE(9, 9, "z", 9.0)).
		And(r4.In(Record4[int64, int64, string, float64]{V1: 1, V2: 2, V3: "a", V4: 1.0})).
		And(r4.NotIn(Record4[int64, int64, string, float64]{V1: 2, V2: 3, V3: "b", V4: 2.0})).
		SQL(); err != nil {
		t.Fatalf("Row4 err: %v", err)
	}

	// Nil field guard.
	if _, _, err := Select1(Book.ID).From(Book).Where(Row2[int64, int64](nil, Book.ID).EQ(1, 2)).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("Row2 nil expected ErrNilOperand, got %v", err)
	}
}

func TestSeekKeysetPaginationAndParamLimitWithTies(t *testing.T) {
	// Uniform ASC -> compact tuple comparison.
	qAsc := Select2(Book.Price, Book.ID).
		From(Book).
		Where(Book.AuthorID.EQ(7)).
		OrderBy2(Asc(Book.Price), Asc(Book.ID)).
		Seek(29.50, 10).
		LimitParam(20)
	sAsc, aAsc, err := qAsc.SQL()
	if err != nil {
		t.Fatalf("Seek uniform ASC err: %v", err)
	}
	wantAsc := `SELECT "book"."price", "book"."id" FROM "book" WHERE ("book"."author_id" = $1 AND ("book"."price", "book"."id") > ($2, $3)) ORDER BY "book"."price" ASC, "book"."id" ASC LIMIT $4`
	if sAsc != wantAsc || len(aAsc) != 4 {
		t.Fatalf("Seek uniform ASC:\n got: %s (args=%v)\nwant: %s", sAsc, aAsc, wantAsc)
	}

	// Mixed DESC + ASC -> exact lexicographic expansion.
	qMixed := Select2(Book.Price, Book.ID).
		From(Book).
		OrderBy2(Desc(Book.Price).WithNullsLast(), Asc(Book.ID).WithNullsFirst()).
		Seek(39.99, 5).
		Limit(10)
	sMixed, aMixed, err := qMixed.SQL()
	if err != nil {
		t.Fatalf("Seek mixed err: %v", err)
	}
	wantMixed := `SELECT "book"."price", "book"."id" FROM "book" WHERE (("book"."price" < $1 OR "book"."price" IS NULL) OR ("book"."price" = $2 AND "book"."id" > $3)) ORDER BY "book"."price" DESC NULLS LAST, "book"."id" ASC NULLS FIRST LIMIT 10`
	if sMixed != wantMixed || len(aMixed) != 3 {
		t.Fatalf("Seek mixed:\n got: %s (args=%v)\nwant: %s", sMixed, aMixed, wantMixed)
	}

	// SeekBefore flips operators.
	sBack, _, err := Select1(Book.ID).From(Book).OrderBy1(Asc(Book.ID)).SeekBefore(10).SQL()
	if err != nil || sBack != `SELECT "book"."id" FROM "book" WHERE "book"."id" < $1 ORDER BY "book"."id" ASC` {
		t.Fatalf("SeekBefore = %q err=%v", sBack, err)
	}

	// OrderBy3 and OrderBy4.
	if _, _, err := Select1(Book.ID).From(Book).OrderBy3(Asc(Book.Price), Desc(Book.Title), Asc(Book.ID)).Seek(10.0, "Go", 1).SQL(); err != nil {
		t.Fatalf("OrderBy3 err: %v", err)
	}
	if _, _, err := Select1(Book.ID).From(Book).OrderBy4(Asc(Book.Price), Desc(Book.Title), Asc(Book.AuthorID), Desc(Book.ID)).SeekBefore(10.0, "Go", 2, 1).SQL(); err != nil {
		t.Fatalf("OrderBy4 err: %v", err)
	}

	// Parameterized LimitParam / OffsetParam / LimitField & SQLite offset-without-limit.
	sParamLite, aParamLite, err := Select1(Book.ID).From(Book).OrderBy(Book.ID.Asc()).OffsetParam(5).SQLFor(SQLite())
	if err != nil || sParamLite != `SELECT "book"."id" FROM "book" ORDER BY "book"."id" ASC LIMIT -1 OFFSET ?` || len(aParamLite) != 1 {
		t.Fatalf("SQLite OffsetParam = %q args=%v err=%v", sParamLite, aParamLite, err)
	}
	sFieldLim, _, err := Select1(Book.ID).From(Book).LimitField(Val(int64(15))).SQL()
	if err != nil || sFieldLim != `SELECT "book"."id" FROM "book" LIMIT $1` {
		t.Fatalf("LimitField = %q err=%v", sFieldLim, err)
	}

	// WithTies on PostgreSQL vs SQLite, inline and parameterized.
	qTies := Select1(Book.Title).From(Book).OrderBy(Book.Price.Desc()).Limit(2).Offset(1).WithTies()
	pgTies, _, err := qTies.SQLFor(Postgres())
	if err != nil || pgTies != `SELECT "book"."title" FROM "book" ORDER BY "book"."price" DESC OFFSET 1 ROWS FETCH FIRST 2 ROWS WITH TIES` {
		t.Fatalf("PG WithTies = %q err=%v", pgTies, err)
	}
	if _, _, err := qTies.SQLFor(SQLite()); !errors.Is(err, ErrWithTiesUnsupported) {
		t.Fatalf("SQLite WithTies expected ErrWithTiesUnsupported, got %v", err)
	}
	qTiesParam := Select1(Book.Title).From(Book).OrderBy(Book.Price.Desc()).LimitParam(2).OffsetParam(1).WithTies()
	pgTiesP, argsTiesP, err := qTiesParam.SQLFor(Postgres())
	if err != nil || pgTiesP != `SELECT "book"."title" FROM "book" ORDER BY "book"."price" DESC OFFSET ($1) ROWS FETCH FIRST ($2) ROWS WITH TIES` || len(argsTiesP) != 2 {
		t.Fatalf("PG WithTies param = %q args=%v err=%v", pgTiesP, argsTiesP, err)
	}
	if _, _, err := Select1(Book.Title).From(Book).OrderBy(Book.Price.Desc()).WithTies().SQLFor(Postgres()); !errors.Is(err, ErrWithTiesRequiresLimit) {
		t.Fatalf("WithTies without Limit expected ErrWithTiesRequiresLimit, got %v", err)
	}

	// SetOp LimitParam / OffsetParam / WithTies.
	u := Select1(Book.Title).From(Book).Union(Select1(Book.Title).From(Book)).OrderBy(Book.Title.Asc()).LimitParam(5).WithTies()
	if _, _, err := u.SQLFor(Postgres()); err != nil {
		t.Fatalf("SetOp LimitParam+WithTies err: %v", err)
	}
}
