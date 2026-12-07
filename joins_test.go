package gooq

import (
	"errors"
	"testing"
)

func TestAdvancedJoinsAndDistinctOn(t *testing.T) {
	// FullJoin & CrossJoin.
	qFull, _, err := Select2(Book.Title, Author.Name).
		From(Book).
		FullJoin(Author).On(Book.AuthorID.EQField(Author.ID)).
		CrossJoin(Author.As("a2")).
		SQL()
	if err != nil {
		t.Fatalf("FullJoin/CrossJoin err: %v", err)
	}
	wantFull := `SELECT "book"."title", "author"."name" FROM "book" FULL JOIN "author" ON "book"."author_id" = "author"."id" CROSS JOIN "author" "a2"`
	if qFull != wantFull {
		t.Fatalf("FullJoin/CrossJoin:\n got: %s\nwant: %s", qFull, wantFull)
	}

	// JOIN ... USING.
	qUsing, _, err := Select1(Book.Title).
		From(Book).
		InnerJoin(Author).Using(Book.ID).
		SQL()
	if err != nil || qUsing != `SELECT "book"."title" FROM "book" INNER JOIN "author" USING ("id")` {
		t.Fatalf("Using = %q err=%v", qUsing, err)
	}
	if _, _, err := Select1(Book.Title).From(Book).Join(Author).Using().SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("Using() expected ErrNilOperand, got %v", err)
	}

	// OnKey (parent direction, child direction, aliased table, composite key).
	fk := ForeignKeyMeta{
		Name:       "book_author_id_fkey",
		Columns:    []string{"author_id"},
		RefTable:   "author",
		RefColumns: []string{"id"},
	}
	qOnKeyParent, _, err := Select2(Book.Title, Author.As("a").Name).
		From(Book).
		InnerJoin(Author.As("a")).OnKey(fk).
		SQL()
	if err != nil || qOnKeyParent != `SELECT "book"."title", "a"."name" FROM "book" INNER JOIN "author" "a" ON "book"."author_id" = "a"."id"` {
		t.Fatalf("OnKey parent = %q err=%v", qOnKeyParent, err)
	}
	qOnKeyChild, _, err := Select2(Author.As("a").Name, Book.As("b").Title).
		From(Author.As("a")).
		LeftJoin(Book.As("b")).OnKey(fk).
		SQL()
	if err != nil || qOnKeyChild != `SELECT "a"."name", "b"."title" FROM "author" "a" LEFT JOIN "book" "b" ON "b"."author_id" = "a"."id"` {
		t.Fatalf("OnKey child = %q err=%v", qOnKeyChild, err)
	}
	compFK := ForeignKeyMeta{Name: "fk_comp", Columns: []string{"a", "b"}, RefTable: "author", RefColumns: []string{"x", "y"}}
	qComp, _, err := Select1(Book.ID).From(Book).Join(Author).OnKey(compFK).SQL()
	if err != nil || qComp != `SELECT "book"."id" FROM "book" JOIN "author" ON ("book"."a" = "author"."x" AND "book"."b" = "author"."y")` {
		t.Fatalf("OnKey composite = %q err=%v", qComp, err)
	}
	if _, _, err := Select1(Book.ID).From(Book).Join(Author).OnKey(ForeignKeyMeta{}).SQL(); !errors.Is(err, ErrInvalidForeignKey) {
		t.Fatalf("OnKey empty expected ErrInvalidForeignKey, got %v", err)
	}

	// LeftSemiJoin and LeftAntiJoin with subsequent Where/Or.
	qSemiAnti, args, err := Select1(Author.Name).
		From(Author).
		LeftSemiJoin(Book).On(Book.AuthorID.EQField(Author.ID)).
		LeftAntiJoin(Book.As("cheap")).On(Book.As("cheap").AuthorID.EQField(Author.ID).And(Book.As("cheap").Price.LT(10.0))).
		Where(Author.Name.EQ("Alan")).Or(Author.Name.EQ("Brian")).
		SQL()
	if err != nil {
		t.Fatalf("Semi/Anti err: %v", err)
	}
	wantSA := `SELECT "author"."name" FROM "author" WHERE ((EXISTS (SELECT 1 FROM "book" WHERE "book"."author_id" = "author"."id") AND NOT EXISTS (SELECT 1 FROM "book" "cheap" WHERE ("cheap"."author_id" = "author"."id" AND "cheap"."price" < $1))) AND ("author"."name" = $2 OR "author"."name" = $3))`
	if qSemiAnti != wantSA || len(args) != 3 {
		t.Fatalf("Semi/Anti:\n got: %s (args=%v)\nwant: %s", qSemiAnti, args, wantSA)
	}

	// Lateral joins (Postgres native, SQLite ErrLateralUnsupported).
	topBook := Select1(Book.Title).From(Book).Where(Book.AuthorID.EQField(Author.ID)).OrderBy(Book.Price.Desc()).Limit(1).AsTable("top_book")
	qLat := Select2(Author.Name, topBook.Field(Book.Title)).
		From(Author).
		LeftJoinLateral(topBook).On(True())
	latPG, _, err := qLat.SQLFor(Postgres())
	if err != nil {
		t.Fatalf("Lateral PG err: %v", err)
	}
	wantLat := `SELECT "author"."name", "top_book"."title" FROM "author" LEFT JOIN LATERAL (SELECT "book"."title" FROM "book" WHERE "book"."author_id" = "author"."id" ORDER BY "book"."price" DESC LIMIT 1) AS "top_book" ON 1 = 1`
	if latPG != wantLat {
		t.Fatalf("Lateral PG:\n got: %s\nwant: %s", latPG, wantLat)
	}
	if _, _, err := qLat.SQLFor(SQLite()); !errors.Is(err, ErrLateralUnsupported) {
		t.Fatalf("Lateral SQLite expected ErrLateralUnsupported, got %v", err)
	}
	if _, _, err := Select2(Author.Name, topBook.Field(Book.Title)).From(Author).CrossJoinLateral(topBook).SQLFor(Postgres()); err != nil {
		t.Fatalf("CrossJoinLateral PG err: %v", err)
	}
	if _, _, err := Select2(Author.Name, topBook.Field(Book.Title)).From(Author).InnerJoinLateral(topBook).On(True()).SQLFor(Postgres()); err != nil {
		t.Fatalf("InnerJoinLateral PG err: %v", err)
	}

	// DistinctOn (Postgres native, SQLite ErrDistinctOnUnsupported).
	qDO := Select2(Book.AuthorID, Book.Title).DistinctOn(Book.AuthorID).From(Book).OrderBy(Book.AuthorID.Asc(), Book.Price.Desc())
	doPG, _, err := qDO.SQLFor(Postgres())
	if err != nil || doPG != `SELECT DISTINCT ON ("book"."author_id") "book"."author_id", "book"."title" FROM "book" ORDER BY "book"."author_id" ASC, "book"."price" DESC` {
		t.Fatalf("DistinctOn PG = %q err=%v", doPG, err)
	}
	if _, _, err := qDO.SQLFor(SQLite()); !errors.Is(err, ErrDistinctOnUnsupported) {
		t.Fatalf("DistinctOn SQLite expected ErrDistinctOnUnsupported, got %v", err)
	}
	if _, _, err := Select1(Book.ID).DistinctOn().From(Book).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("DistinctOn() expected ErrNilOperand, got %v", err)
	}
}
