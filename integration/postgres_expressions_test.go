package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cgardev/gooq"
	"github.com/cgardev/gooq/integration/internal/db"
)

// postgres_expressions_test.go exercises the field-expression operands end to end
// against the real PostgreSQL container: the NOT BETWEEN predicate, field-to-field
// comparators, field-operand arithmetic, unary negation, and string
// concatenation that mixes bound literals with a column operand. All tests bind
// the default (PostgreSQL) dialect, so they never call Using.

func TestPostgresNotBetween(t *testing.T) {
	t.Run("keeps only the prices outside the range", func(t *testing.T) {
		ctx, tx := library(t)

		rows, err := gooq.Select1(db.Book.Id).
			From(db.Book).
			Where(db.Book.Price.NotBetween(35.00, 50.00)).
			OrderBy(db.Book.Id.Asc()).
			Fetch(ctx, tx)
		noError(t, "not between price range", err)

		// Seeded prices are 39.99, 29.50, and 45.00; only 29.50 falls outside
		// [35.00, 50.00].
		equal(t, "rows outside range", len(rows), 1)
		equal(t, "the matching book", rows[0].V1, bookPractice)
	})
}

func TestPostgresFieldComparator(t *testing.T) {
	t.Run("compares two columns of the same row", func(t *testing.T) {
		ctx, tx := library(t)

		// Joining book to author by identity, the predicate references two
		// identifiers rather than a bound value; every seeded book has a matching
		// author, so all three rows satisfy "author id is not different from the
		// book's author id".
		rows, err := gooq.Select1(db.Book.Title).
			From(db.Book).
			InnerJoin(db.Author).On(db.Book.AuthorId.EQField(db.Author.Id)).
			Where(db.Author.Id.NEField(db.Book.AuthorId).Not()).
			OrderBy(db.Book.Id.Asc()).
			Fetch(ctx, tx)
		noError(t, "field comparator join", err)

		equal(t, "matched rows", len(rows), 3)
		equal(t, "first matched book", rows[0].V1, "The Go Programming Language")
	})
}

func TestPostgresNumericArithField(t *testing.T) {
	t.Run("derives a value from two columns of the same row", func(t *testing.T) {
		ctx, tx := library(t)

		// rating + rating doubles the seeded rating; selecting it back proves the
		// arithmetic renders both operands as identifiers and computes in the
		// database. The first Go review has a rating of 5, so the doubled value is
		// 10.
		doubled := db.Review.Rating.AddField(db.Review.Rating)
		rows, err := gooq.Select1(doubled).
			From(db.Review).
			Where(db.Review.Id.EQ(reviewGoFirst)).
			Fetch(ctx, tx)
		noError(t, "doubled rating", err)

		equal(t, "count", len(rows), 1)
		equal(t, "doubled rating", rows[0].V1, int64(10))
	})
}

func TestPostgresNumericNeg(t *testing.T) {
	t.Run("negates a numeric column", func(t *testing.T) {
		ctx, tx := library(t)

		negated := db.Review.Rating.Neg()
		rows, err := gooq.Select1(negated).
			From(db.Review).
			Where(db.Review.Id.EQ(reviewGoFirst)).
			Fetch(ctx, tx)
		noError(t, "negated rating", err)

		equal(t, "count", len(rows), 1)
		equal(t, "negated rating", rows[0].V1, int64(-5))
	})
}

func TestPostgresStringPredicates(t *testing.T) {
	t.Run("matches titles by literal fragments", func(t *testing.T) {
		ctx, tx := library(t)

		// Every seeded title contains "Programming", one starts with "The C",
		// and two end with "Language".
		containing, err := gooq.Select1(db.Book.Id).
			From(db.Book).
			Where(db.Book.Title.Contains("Programming")).
			Fetch(ctx, tx)
		noError(t, "titles containing Programming", err)
		equal(t, "containing count", len(containing), 3)

		starting, err := gooq.Select1(db.Book.Title).
			From(db.Book).
			Where(db.Book.Title.StartsWith("The C")).
			Fetch(ctx, tx)
		noError(t, "titles starting with The C", err)
		equal(t, "starting count", len(starting), 1)
		equal(t, "starting title", starting[0].V1, "The C Programming Language")

		ending, err := gooq.Select1(db.Book.Id).
			From(db.Book).
			Where(db.Book.Title.EndsWith("Language")).
			OrderBy(db.Book.Id.Asc()).
			Fetch(ctx, tx)
		noError(t, "titles ending with Language", err)
		equal(t, "ending count", len(ending), 2)
		equal(t, "first ending match", ending[0].V1, bookGo)
		equal(t, "second ending match", ending[1].V1, bookC)
	})

	t.Run("matches LIKE wildcard characters literally", func(t *testing.T) {
		ctx, tx := library(t)

		// The first label contains the literal text "50%"; the second would
		// also match an unescaped "%50%%" pattern because it contains "50".
		// Only the first row coming back proves the wildcards are escaped.
		_, err := gooq.InsertInto(db.Tag).
			Columns(db.Tag.Id, db.Tag.BookId, db.Tag.Label).
			Values("d0000000-0000-0000-0000-000000000001", bookGo, "50%_deal").
			Values("d0000000-0000-0000-0000-000000000002", bookGo, "500 deal").
			Execute(ctx, tx)
		noError(t, "seed tags", err)

		rows, err := gooq.Select1(db.Tag.Label).
			From(db.Tag).
			Where(db.Tag.Label.Contains("50%")).
			Fetch(ctx, tx)
		noError(t, "labels containing 50%", err)
		equal(t, "literal match count", len(rows), 1)
		equal(t, "literal match", rows[0].V1, "50%_deal")
	})
}

func TestPostgresStringExpressions(t *testing.T) {
	t.Run("derives text values from a title column", func(t *testing.T) {
		ctx, tx := library(t)

		// "The Go Programming Language": characters 5-6 spell "Go", the tail
		// from position 20 spells "Language", and "Programming" starts at
		// position 8.
		row, err := gooq.Select4(
			db.Book.Title.Substring(5, 2),
			db.Book.Title.SubstringFrom(20),
			db.Book.Title.Replace("Go", "Rust"),
			db.Book.Title.Position("Programming"),
		).
			From(db.Book).
			Where(db.Book.Id.EQ(bookGo)).
			FetchSingle(ctx, tx)
		noError(t, "derived text values", err)

		equal(t, "substring", row.V1, "Go")
		equal(t, "substring from", row.V2, "Language")
		equal(t, "replace", row.V3, "The Rust Programming Language")
		equal(t, "position", row.V4, int64(8))
	})

	t.Run("reports position zero for absent text", func(t *testing.T) {
		ctx, tx := library(t)

		row, err := gooq.Select1(db.Book.Title.Position("Zebra")).
			From(db.Book).
			Where(db.Book.Id.EQ(bookGo)).
			FetchSingle(ctx, tx)
		noError(t, "absent position", err)
		equal(t, "position", row.V1, int64(0))
	})
}

// postedAtFixture is the deterministic instant used by the temporal field
// tests. Its components are all distinct, so a wrong extraction cannot pass by
// coincidence.
var postedAtFixture = time.Date(2021, time.March, 14, 15, 9, 26, 0, time.UTC)

// seedTimedReview inserts one review carrying the deterministic posted_at
// fixture and returns its identifier.
func seedTimedReview(ctx context.Context, t *testing.T, conn gooq.Querier) string {
	t.Helper()
	const id = "c0000000-0000-0000-0000-000000000099"
	_, err := gooq.InsertInto(db.Review).
		Columns(db.Review.Id, db.Review.BookId, db.Review.Reviewer, db.Review.Rating, db.Review.Body, db.Review.PostedAt).
		Values(id, bookGo, "Chronos", int64(4), text("Timely."), postedAtFixture).
		Execute(ctx, conn)
	noError(t, "seed timed review", err)
	return id
}

func TestPostgresTemporalExtraction(t *testing.T) {
	t.Run("extracts every component of a timestamp", func(t *testing.T) {
		ctx, tx := library(t)
		id := seedTimedReview(ctx, t, tx)

		row, err := gooq.Select6(
			db.Review.PostedAt.Year(),
			db.Review.PostedAt.Month(),
			db.Review.PostedAt.Day(),
			db.Review.PostedAt.Hour(),
			db.Review.PostedAt.Minute(),
			db.Review.PostedAt.Second(),
		).
			From(db.Review).
			Where(db.Review.Id.EQ(id)).
			FetchSingle(ctx, tx)
		noError(t, "extract components", err)

		equal(t, "year", row.V1, int64(2021))
		equal(t, "month", row.V2, int64(3))
		equal(t, "day", row.V3, int64(14))
		equal(t, "hour", row.V4, int64(15))
		equal(t, "minute", row.V5, int64(9))
		equal(t, "second", row.V6, int64(26))
	})
}

func TestPostgresTemporalArithmetic(t *testing.T) {
	t.Run("shifts a timestamp by whole units", func(t *testing.T) {
		ctx, tx := library(t)
		id := seedTimedReview(ctx, t, tx)

		row, err := gooq.Select2(
			db.Review.PostedAt.AddDays(3),
			db.Review.PostedAt.AddYears(-1),
		).
			From(db.Review).
			Where(db.Review.Id.EQ(id)).
			FetchSingle(ctx, tx)
		noError(t, "shifted timestamps", err)

		if want := postedAtFixture.AddDate(0, 0, 3); !row.V1.Equal(want) {
			t.Errorf("three days later = %v, want %v", row.V1, want)
		}
		if want := postedAtFixture.AddDate(-1, 0, 0); !row.V2.Equal(want) {
			t.Errorf("one year earlier = %v, want %v", row.V2, want)
		}
	})

	t.Run("compares against the current timestamp", func(t *testing.T) {
		ctx, tx := library(t)
		id := seedTimedReview(ctx, t, tx)

		// The fixture lies in the past, so the review must satisfy the
		// predicate against CURRENT_TIMESTAMP.
		rows, err := gooq.Select1(db.Review.Id).
			From(db.Review).
			Where(db.Review.PostedAt.LTField(gooq.CurrentTimestamp()).And(db.Review.Id.EQ(id))).
			Fetch(ctx, tx)
		noError(t, "posted before now", err)
		equal(t, "count", len(rows), 1)
	})
}

func TestPostgresJSONOperators(t *testing.T) {
	t.Run("filters on an attribute extracted as text", func(t *testing.T) {
		ctx, tx := library(t)

		// Two of the three seeded attribute documents carry the paperback
		// format.
		rows, err := gooq.Select1(db.Book.Id).
			From(db.Book).
			Where(db.Book.Attributes.GetAttributeAsText("format").EQ("paperback")).
			OrderBy(db.Book.Id.Asc()).
			Fetch(ctx, tx)
		noError(t, "paperback books", err)
		equal(t, "paperback count", len(rows), 2)
		equal(t, "first paperback", rows[0].V1, bookGo)
		equal(t, "second paperback", rows[1].V1, bookC)
	})

	t.Run("traverses a nested document by chaining accessors", func(t *testing.T) {
		ctx, tx := library(t)

		// The Go book's languages array is ["en", "es"].
		row, err := gooq.Select1(db.Book.Attributes.GetAttribute("languages").GetElementAsText(1)).
			From(db.Book).
			Where(db.Book.Id.EQ(bookGo)).
			FetchSingle(ctx, tx)
		noError(t, "second language", err)
		equal(t, "second language", row.V1, "es")
	})

	t.Run("returns an attribute as a JSON document", func(t *testing.T) {
		ctx, tx := library(t)

		row, err := gooq.Select1(db.Book.Attributes.GetAttribute("languages")).
			From(db.Book).
			Where(db.Book.Id.EQ(bookGo)).
			FetchSingle(ctx, tx)
		noError(t, "languages document", err)

		var languages []string
		noError(t, "unmarshal languages", json.Unmarshal(row.V1, &languages))
		equal(t, "language count", len(languages), 2)
		equal(t, "first language", languages[0], "en")
		equal(t, "second language", languages[1], "es")
	})
}

func TestPostgresConcat(t *testing.T) {
	t.Run("concatenates a column between two bound literals", func(t *testing.T) {
		ctx, tx := library(t)

		// "Author: <name>!" wraps the name column between two bound literals.
		greeting := gooq.Concat("Author: ", db.Author.Name, "!")
		rows, err := gooq.Select1(greeting).
			From(db.Author).
			Where(db.Author.Id.EQ(authorDonovan)).
			Fetch(ctx, tx)
		noError(t, "concatenated name", err)

		equal(t, "count", len(rows), 1)
		equal(t, "concatenation", rows[0].V1, "Author: Alan Donovan!")
	})
}
