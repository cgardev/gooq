package integration

import (
	"encoding/json"
	"testing"

	"github.com/cgardev/gooq"
	"github.com/cgardev/gooq/integration/internal/db"
)

// sqlite_expressions_test.go exercises the field-expression operands end to end
// against the pure-Go SQLite database: the NOT BETWEEN predicate, field-to-field
// comparators, field-operand arithmetic, unary negation, and string
// concatenation that mixes bound literals with a column operand.

// TestSQLiteNotBetweenExec verifies the NOT BETWEEN predicate against SQLite.
func TestSQLiteNotBetweenExec(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	rows, err := gooq.Select1(db.Book.Id).
		From(db.Book).
		Where(db.Book.Price.NotBetween(35.00, 50.00)).
		OrderBy(db.Book.Id.Asc()).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "not between price range", err)

	// Seeded prices are 39.99, 29.50, and 45.00; only 29.50 falls outside
	// [35.00, 50.00].
	equal(t, "rows outside range", len(rows), 1)
	equal(t, "the matching book", rows[0].V1, bookPractice)
}

// TestSQLiteFieldComparatorExec verifies the field-to-field comparators execute
// against SQLite, comparing two columns of the same row rather than a column
// against a bound value.
func TestSQLiteFieldComparatorExec(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	// The seeded "Go" book is the only one whose editor matches a specific
	// author; here the comparison joins book to author by identity so the
	// predicate references two identifiers, not a bound value.
	rows, err := gooq.Select1(db.Book.Title).
		From(db.Book).
		InnerJoin(db.Author).On(db.Book.AuthorId.EQField(db.Author.Id)).
		Where(db.Author.Id.NEField(db.Book.AuthorId).Not()).
		OrderBy(db.Book.Id.Asc()).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "field comparator join", err)

	// Every seeded book has a matching author, so all three rows satisfy the
	// "author id is not different from the book's author id" predicate.
	equal(t, "matched rows", len(rows), 3)
	equal(t, "first matched book", rows[0].V1, "The Go Programming Language")
}

// TestSQLiteNumericArithFieldExec verifies field-operand arithmetic executes
// against SQLite by deriving a value from two columns of the same row.
func TestSQLiteNumericArithFieldExec(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	// rating + rating doubles the seeded rating; selecting it back proves the
	// arithmetic expression renders both operands as identifiers and computes in
	// the database.
	doubled := db.Review.Rating.AddField(db.Review.Rating)
	rows, err := gooq.Select1(doubled).
		From(db.Review).
		Where(db.Review.Id.EQ(reviewGoFirst)).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "doubled rating", err)

	// The first Go review has a rating of 5, so the doubled value is 10.
	equal(t, "count", len(rows), 1)
	equal(t, "doubled rating", rows[0].V1, int64(10))
}

// TestSQLiteNumericNegExec verifies unary negation executes against SQLite.
func TestSQLiteNumericNegExec(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	negated := db.Review.Rating.Neg()
	rows, err := gooq.Select1(negated).
		From(db.Review).
		Where(db.Review.Id.EQ(reviewGoFirst)).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "negated rating", err)

	equal(t, "count", len(rows), 1)
	equal(t, "negated rating", rows[0].V1, int64(-5))
}

// TestSQLiteStringPredicates verifies the literal-text predicates execute
// against SQLite, including the escaping of LIKE wildcard characters.
func TestSQLiteStringPredicates(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	// Every seeded title contains "Programming" and two end with "Language".
	containing, err := gooq.Select1(db.Book.Id).
		From(db.Book).
		Where(db.Book.Title.Contains("Programming")).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "titles containing Programming", err)
	equal(t, "containing count", len(containing), 3)

	ending, err := gooq.Select1(db.Book.Id).
		From(db.Book).
		Where(db.Book.Title.EndsWith("Language")).
		OrderBy(db.Book.Id.Asc()).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "titles ending with Language", err)
	equal(t, "ending count", len(ending), 2)

	// The first label contains the literal text "50%"; the second would also
	// match an unescaped "%50%%" pattern because it contains "50". Only the
	// first row coming back proves the wildcards are escaped.
	_, err = gooq.InsertInto(db.Tag).
		Columns(db.Tag.Id, db.Tag.BookId, db.Tag.Label).
		Values("d0000000-0000-0000-0000-000000000001", bookGo, "50%_deal").
		Values("d0000000-0000-0000-0000-000000000002", bookGo, "500 deal").
		Using(gooq.SQLite()).
		Execute(ctx, conn)
	noError(t, "seed tags", err)

	labels, err := gooq.Select1(db.Tag.Label).
		From(db.Tag).
		Where(db.Tag.Label.Contains("50%")).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "labels containing 50%", err)
	equal(t, "literal match count", len(labels), 1)
	equal(t, "literal match", labels[0].V1, "50%_deal")
}

// TestSQLiteStringExpressions verifies the text-deriving expressions execute
// against SQLite: SUBSTR, REPLACE, and the INSTR-backed Position.
func TestSQLiteStringExpressions(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	// "The Go Programming Language": characters 5-6 spell "Go", the tail from
	// position 20 spells "Language", and "Programming" starts at position 8.
	row, err := gooq.Select4(
		db.Book.Title.Substring(5, 2),
		db.Book.Title.SubstringFrom(20),
		db.Book.Title.Replace("Go", "Rust"),
		db.Book.Title.Position("Programming"),
	).
		From(db.Book).
		Where(db.Book.Id.EQ(bookGo)).
		Using(gooq.SQLite()).
		FetchSingle(ctx, conn)
	noError(t, "derived text values", err)

	equal(t, "substring", row.V1, "Go")
	equal(t, "substring from", row.V2, "Language")
	equal(t, "replace", row.V3, "The Rust Programming Language")
	equal(t, "position", row.V4, int64(8))
}

// TestSQLiteTemporalExtraction verifies the STRFTIME-backed component
// extraction executes against SQLite. Every seeded row carries the createdAt
// fixture (2024-01-02 09:30:00 UTC), stored in the ISO-8601 text form the
// driver's "_time_format=sqlite" option produces.
func TestSQLiteTemporalExtraction(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	row, err := gooq.Select5(
		db.Book.CreatedAt.Year(),
		db.Book.CreatedAt.Month(),
		db.Book.CreatedAt.Day(),
		db.Book.CreatedAt.Hour(),
		db.Book.CreatedAt.Minute(),
	).
		From(db.Book).
		Where(db.Book.Id.EQ(bookGo)).
		Using(gooq.SQLite()).
		FetchSingle(ctx, conn)
	noError(t, "extract components", err)

	equal(t, "year", row.V1, int64(2024))
	equal(t, "month", row.V2, int64(1))
	equal(t, "day", row.V3, int64(2))
	equal(t, "hour", row.V4, int64(9))
	equal(t, "minute", row.V5, int64(30))
}

// TestSQLiteTemporalArithmetic verifies the DATETIME-backed calendar
// arithmetic executes against SQLite. The shifted value is projected through a
// CAST to text, because SQLite's DATETIME returns text rather than a value the
// driver converts back into a time.Time.
func TestSQLiteTemporalArithmetic(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	row, err := gooq.Select2(
		gooq.Cast[string](db.Book.CreatedAt.AddDays(1), "TEXT"),
		gooq.Cast[string](db.Book.CreatedAt.AddMonths(-1), "TEXT"),
	).
		From(db.Book).
		Where(db.Book.Id.EQ(bookGo)).
		Using(gooq.SQLite()).
		FetchSingle(ctx, conn)
	noError(t, "shifted timestamps", err)

	equal(t, "one day later", row.V1, "2024-01-03 09:30:00")
	equal(t, "one month earlier", row.V2, "2023-12-02 09:30:00")

	// The stored instant lies in the past, so the row must satisfy the
	// predicate against CURRENT_TIMESTAMP.
	rows, err := gooq.Select1(db.Book.Id).
		From(db.Book).
		Where(db.Book.CreatedAt.LTField(gooq.CurrentTimestamp()).And(db.Book.Id.EQ(bookGo))).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "created before now", err)
	equal(t, "count", len(rows), 1)
}

// TestSQLiteJSONOperators verifies the "->" and "->>" accessors execute
// against SQLite, which supports the operators natively since version 3.38.
func TestSQLiteJSONOperators(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	// Two of the three seeded attribute documents carry the paperback format.
	rows, err := gooq.Select1(db.Book.Id).
		From(db.Book).
		Where(db.Book.Attributes.GetAttributeAsText("format").EQ("paperback")).
		OrderBy(db.Book.Id.Asc()).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "paperback books", err)
	equal(t, "paperback count", len(rows), 2)
	equal(t, "first paperback", rows[0].V1, bookGo)
	equal(t, "second paperback", rows[1].V1, bookC)

	// The Go book's languages array is ["en", "es"].
	second, err := gooq.Select1(db.Book.Attributes.GetAttribute("languages").GetElementAsText(1)).
		From(db.Book).
		Where(db.Book.Id.EQ(bookGo)).
		Using(gooq.SQLite()).
		FetchSingle(ctx, conn)
	noError(t, "second language", err)
	equal(t, "second language", second.V1, "es")

	// The whole array comes back as a JSON document. SQLite returns the "->"
	// result as text, which database/sql does not convert into the named
	// json.RawMessage type, so the document is projected through a CAST to
	// text and decoded from there.
	languagesRow, err := gooq.Select1(gooq.Cast[string](db.Book.Attributes.GetAttribute("languages"), "TEXT")).
		From(db.Book).
		Where(db.Book.Id.EQ(bookGo)).
		Using(gooq.SQLite()).
		FetchSingle(ctx, conn)
	noError(t, "languages document", err)

	var languages []string
	noError(t, "unmarshal languages", json.Unmarshal([]byte(languagesRow.V1), &languages))
	equal(t, "language count", len(languages), 2)
	equal(t, "second language element", languages[1], "es")
}

// TestSQLiteConcatExec verifies string concatenation executes against SQLite,
// mixing bound literals with a column operand. The column renders as an
// identifier while the surrounding literals bind.
func TestSQLiteConcatExec(t *testing.T) {
	ctx, conn := sqliteLibrary(t)

	// "Author: <name>!" wraps the name column between two bound literals.
	greeting := gooq.Concat("Author: ", db.Author.Name, "!")
	rows, err := gooq.Select1(greeting).
		From(db.Author).
		Where(db.Author.Id.EQ(authorDonovan)).
		Using(gooq.SQLite()).
		Fetch(ctx, conn)
	noError(t, "concatenated name", err)

	equal(t, "count", len(rows), 1)
	equal(t, "concatenation", rows[0].V1, "Author: Alan Donovan!")
}
