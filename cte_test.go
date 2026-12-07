package gooq

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"
)

func TestCTE_SelectRecursiveMaterializedAndDML(t *testing.T) {
	expensive := NameCTE("expensive_books").
		Columns("book_id", "book_title").
		AsMaterialized(
			Select2(Book.ID, Book.Title).From(Book).Where(Book.Price.GT(30.0)),
		)
	notMat := AsCTE("cheap_books", Select1(Book.ID).From(Book).Where(Book.Price.LT(10.0))).NotMaterialized()

	q := With(expensive).With(notMat).
		Select2(expensive.Column[int64]("book_id"), expensive.Column[string]("book_title")).
		From(expensive).
		Where(expensive.Column[int64]("book_id").InSubquery(Select1(notMat.Field(Book.ID)).From(notMat)))

	got, args, err := q.SQL()
	if err != nil {
		t.Fatalf("CTE SELECT SQL err: %v", err)
	}
	want := `WITH "expensive_books" ("book_id", "book_title") AS MATERIALIZED (SELECT "book"."id", "book"."title" FROM "book" WHERE "book"."price" > $1), "cheap_books" AS NOT MATERIALIZED (SELECT "book"."id" FROM "book" WHERE "book"."price" < $2) SELECT "expensive_books"."book_id", "expensive_books"."book_title" FROM "expensive_books" WHERE "expensive_books"."book_id" IN (SELECT "cheap_books"."id" FROM "cheap_books")`
	if got != want || len(args) != 2 {
		t.Fatalf("CTE SELECT:\n got: %s (args=%v)\nwant: %s", got, args, want)
	}

	// CTE alias for self-join and RenderMapping immunity.
	e2 := expensive.As("e2")
	b := newBuilderWithMapping(Postgres(), RenderMapping{Tables: map[string]string{"expensive_books": "renamed", "book": "t_book"}})
	With(expensive).Select1(e2.Column[int64]("book_id")).From(e2).render(b)
	mappedSQL, _, err := b.result()
	if err != nil {
		t.Fatalf("CTE mapping err: %v", err)
	}
	wantMapped := `WITH "expensive_books" ("book_id", "book_title") AS MATERIALIZED (SELECT "t_book"."id", "t_book"."title" FROM "t_book" WHERE "t_book"."price" > $1) SELECT "e2"."book_id" FROM "expensive_books" "e2"`
	if mappedSQL != wantMapped {
		t.Fatalf("CTE mapping:\n got: %s\nwant: %s", mappedSQL, wantMapped)
	}

	// Recursive CTE.
	numsRef := NameCTE("nums").Columns("n")
	base := Select1(Val(int64(1)))
	rec := Select1(Raw[int64]("n + 1")).From(numsRef.As(base)).Where(Raw[int64]("n").LT(5))
	nums := numsRef.As(base.UnionAll(rec))
	recQ := WithRecursive(nums).Select1(nums.Column[int64]("n")).From(nums)
	recSQL, recArgs, err := recQ.SQL()
	if err != nil {
		t.Fatalf("Recursive CTE err: %v", err)
	}
	if len(recArgs) != 2 {
		t.Fatalf("expected 2 args in recursive CTE, got %v in %s", recArgs, recSQL)
	}

	// With.Query wrapping a compound set operation.
	c1 := AsCTE("c1", Select1(Book.Title).From(Book))
	unionWith := With(c1).Query(
		Select1(c1.Field(Book.Title)).From(c1).Union(Select1(c1.Field(Book.Title)).From(c1)),
	)
	uSQL, _, err := unionWith.SQL()
	if err != nil {
		t.Fatalf("With.Query(Union) err: %v", err)
	}
	wantUnion := `WITH "c1" AS (SELECT "book"."title" FROM "book") SELECT "c1"."title" FROM "c1" UNION SELECT "c1"."title" FROM "c1"`
	if uSQL != wantUnion {
		t.Fatalf("With.Query(Union):\n got: %s\nwant: %s", uSQL, wantUnion)
	}

	// With + Insert / Update / Delete.
	if _, _, err := With(c1).InsertInto(Book).Columns1(Book.Title).Select(Select1(c1.Field(Book.Title)).From(c1)).SQL(); err != nil {
		t.Fatalf("With InsertInto err: %v", err)
	}
	if _, _, err := With(c1).Update(Book).Set(Book.Price.Set(1.0)).From(c1).Where(Book.Title.EQField(c1.Field(Book.Title))).SQL(); err != nil {
		t.Fatalf("With Update err: %v", err)
	}
	if _, _, err := With(c1).DeleteFrom(Book).UsingTable(c1).Where(Book.Title.EQField(c1.Field(Book.Title))).SQL(); err != nil {
		t.Fatalf("With DeleteFrom err: %v", err)
	}

	// Error guards.
	if _, _, err := With().Select1(Book.ID).From(Book).SQL(); !errors.Is(err, ErrEmptyWith) {
		t.Fatalf("With() expected ErrEmptyWith, got %v", err)
	}
	if _, _, err := With(NameCTE(" ").As(Select1(Book.ID).From(Book))).Select1(Book.ID).From(Book).SQL(); !errors.Is(err, ErrInvalidAlias) {
		t.Fatalf("empty CTE name expected ErrInvalidAlias, got %v", err)
	}
	if _, _, err := With(NameCTE("x").Columns("").As(Select1(Book.ID).From(Book))).Select1(Book.ID).From(Book).SQL(); !errors.Is(err, ErrInvalidAlias) {
		t.Fatalf("empty CTE col expected ErrInvalidAlias, got %v", err)
	}
	if _, _, err := With(AsCTE("x", nil)).Select1(Book.ID).From(Book).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("nil CTE query expected ErrNilOperand, got %v", err)
	}
}

func TestDerivedTable_AsTableAndFieldProjectors(t *testing.T) {
	priceCents := ConvertedField(Book.Price, reviewCentsConv)
	sub := Select2(Book.Title, priceCents.As("cents_price")).
		From(Book).
		Where(Book.Price.GT(10.0)).
		AsTable("sub")

	q := Select2(sub.Field(Book.Title), sub.Field(priceCents.As("cents_price"))).
		From(sub).
		Where(sub.Column[string]("title").EQ("Go 1.27"))
	got, args, err := q.SQL()
	if err != nil {
		t.Fatalf("DerivedTable SQL err: %v", err)
	}
	want := `SELECT "sub"."title", "sub"."cents_price" FROM (SELECT "book"."title", "book"."price" AS "cents_price" FROM "book" WHERE "book"."price" > $1) AS "sub" WHERE "sub"."title" = $2`
	if got != want || len(args) != 2 {
		t.Fatalf("DerivedTable:\n got: %s (args=%v)\nwant: %s", got, args, want)
	}

	// Verify Converter.From is preserved through DerivedTable.Field!
	resetFake()
	db := openFakeDB()
	defer db.Close()
	queueRows([]string{"title", "cents_price"}, []driver.Value{"Go 1.27", 39.99})
	row, err := q.FetchSingle(context.Background(), db)
	if err != nil || row.V1 != "Go 1.27" || row.V2 != 3999 {
		t.Fatalf("DerivedTable converted scan = (%+v, %v)", row, err)
	}

	// NullField / NullColumn on DerivedTable & CTE.
	nullSub := NewNullStringField(Book.TableImpl, "subtitle")
	if _, _, err := Select2(sub.NullField(nullSub), sub.NullColumn[string]("opt")).From(sub).SQL(); err != nil {
		t.Fatalf("DerivedTable NullField/NullColumn err: %v", err)
	}

	// Guards.
	if _, _, err := Select1(Book.ID).From(AsTable(Select1(Book.ID).From(Book), " ")).SQL(); !errors.Is(err, ErrInvalidAlias) {
		t.Fatalf("empty derived alias expected ErrInvalidAlias, got %v", err)
	}
	if _, _, err := Select1(Book.ID).From(AsTable(nil, "d")).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("nil derived subquery expected ErrNilOperand, got %v", err)
	}
}
