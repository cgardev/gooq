package integration

import (
	"testing"
	"time"

	"github.com/cgardev/gooq"
	"github.com/cgardev/gooq/integration/internal/db"
)

// postgres_dynamic_select_test.go exercises the dynamic Select end to end
// against the real PostgreSQL container: a projection whose arity is only
// established at run time, the typed Record accessors, and the empty-projection
// SELECT * convenience.

// TestPostgresDynamicSelectGroupByArity aggregates the seeded books under a
// GROUP BY column set assembled at run time, the motivating use case for the
// dynamic Select: a caller-supplied dimension list of unknown arity.
func TestPostgresDynamicSelectGroupByArity(t *testing.T) {
	ctx, tx := library(t)

	groupColumns := []gooq.Field[string]{db.Book.AuthorId}
	fields := []gooq.AnyField{gooq.CountStar().As("total")}
	groupBy := make([]gooq.AnyField, 0, len(groupColumns))
	for _, column := range groupColumns {
		fields = append(fields, column.As("dim_0"))
		groupBy = append(groupBy, column)
	}

	records, err := gooq.Select(fields...).
		From(db.Book).
		GroupBy(groupBy...).
		OrderBy(db.Book.AuthorId.Asc()).
		Fetch(ctx, tx)
	noError(t, "dynamic grouped select", err)

	// The three seeded books are written by two distinct authors: Donovan wrote
	// one and Kernighan wrote two.
	equal(t, "group count", len(records), 2)

	firstAuthor, err := gooq.Value[string](records[0], "dim_0")
	noError(t, "read first group dimension", err)
	equal(t, "first group author", firstAuthor, authorDonovan)
	firstTotal, err := gooq.Value[int64](records[0], "total")
	noError(t, "read first group total", err)
	equal(t, "first group total", firstTotal, int64(1))

	secondTotal, err := gooq.Value[int64](records[1], "total")
	noError(t, "read second group total", err)
	equal(t, "second group total", secondTotal, int64(2))
}

// TestPostgresDynamicSelectTypedValues verifies that dynamic Record values
// carry the projected fields' Go element types against a real driver: text as
// string, numeric expressions as float64, and timestamps as time.Time.
func TestPostgresDynamicSelectTypedValues(t *testing.T) {
	ctx, tx := library(t)

	publishedAt := gooq.Raw[time.Time]("\"book\".\"published_at\"")
	records, err := gooq.Select(db.Book.Title, db.Book.Price, publishedAt.As("published_at")).
		From(db.Book).
		Where(db.Book.Id.EQ(bookGo)).
		Fetch(ctx, tx)
	noError(t, "dynamic typed select", err)
	equal(t, "row count", len(records), 1)

	title, err := gooq.Value[string](records[0], "title")
	noError(t, "read title", err)
	equal(t, "title", title, "The Go Programming Language")

	price, err := gooq.ValueAt[float64](records[0], 1)
	noError(t, "read price", err)
	equal(t, "price", price, 39.99)

	when, ok := records[0].GetByName("published_at").(time.Time)
	if !ok {
		t.Fatalf("published_at = %#v, want time.Time", records[0].GetByName("published_at"))
	}
	if !when.Equal(publishedGo) {
		t.Errorf("published_at = %v, want %v", when, publishedGo)
	}
}

// TestPostgresDynamicSelectAllColumns verifies the empty-projection SELECT *
// convenience: the column names come from the result set.
func TestPostgresDynamicSelectAllColumns(t *testing.T) {
	ctx, tx := library(t)

	records, err := gooq.Select().
		From(db.Book).
		Where(db.Book.Id.EQ(bookGo)).
		Fetch(ctx, tx)
	noError(t, "dynamic select star", err)
	equal(t, "row count", len(records), 1)

	if records[0].Size() == 0 {
		t.Fatalf("expected the record to carry every table column")
	}
	title, err := gooq.Value[string](records[0], "title")
	noError(t, "read title", err)
	equal(t, "title", title, "The Go Programming Language")
}
