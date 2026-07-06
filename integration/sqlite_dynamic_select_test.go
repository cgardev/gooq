package integration

import (
	"testing"

	"github.com/cgardev/gooq"
	"github.com/cgardev/gooq/integration/internal/db"
)

// sqlite_dynamic_select_test.go exercises the dynamic Select end to end against
// the pure-Go SQLite database: the run-time projection with GROUP BY and the
// typed Record accessors under a driver with different native representations.

// TestSQLiteDynamicSelectGroupByArity aggregates the seeded books under a
// run-time GROUP BY column set against SQLite.
func TestSQLiteDynamicSelectGroupByArity(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	records, err := gooq.Select(gooq.CountStar().As("total"), db.Book.AuthorId.As("dim_0")).
		From(db.Book).
		GroupBy(db.Book.AuthorId).
		OrderBy(db.Book.AuthorId.Asc()).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "dynamic grouped select", err)

	// The three seeded books are written by two distinct authors: Donovan wrote
	// one and Kernighan wrote two.
	equal(t, "group count", len(records), 2)

	firstTotal, err := gooq.Value[int64](records[0], "total")
	noError(t, "read first group total", err)
	equal(t, "first group total", firstTotal, int64(1))

	secondAuthor, err := gooq.Value[string](records[1], "dim_0")
	noError(t, "read second group dimension", err)
	equal(t, "second group author", secondAuthor, authorKernighan)
}
