package gooq

import "testing"

// TestStringConcatMethod verifies StringField.Concat mixes bound literals and
// field operands, rendering "||" chains with field operands as identifiers.
func TestStringConcatMethod(t *testing.T) {
	// field || literal || field: the literal binds, the fields render as columns.
	c1 := Author.Name.Concat(" ", Book.Title)
	assertSQL(t, Postgres(), c1, `("author"."name" || $1 || "book"."title")`, " ")
	assertSQL(t, SQLite(), c1, `("author"."name" || ? || "book"."title")`, " ")

	// field || field: both render as columns, nothing binds.
	c2 := Author.Name.Concat(Book.Title)
	assertSQL(t, Postgres(), c2, `("author"."name" || "book"."title")`)
	assertSQL(t, SQLite(), c2, `("author"."name" || "book"."title")`)
}

// TestStringConcatFunction verifies the free Concat function mixes value and
// field operands the same way as the method.
func TestStringConcatFunction(t *testing.T) {
	c := Concat("Mr. ", Author.Name, "!")
	assertSQL(t, Postgres(), c, `($1 || "author"."name" || $2)`, "Mr. ", "!")
	assertSQL(t, SQLite(), c, `(? || "author"."name" || ?)`, "Mr. ", "!")
}

// TestConcatAcceptsFieldString verifies Concat accepts a plain Field[string]
// (not only StringField) as a field operand.
func TestConcatAcceptsFieldString(t *testing.T) {
	var plain Field[string] = NewField[string](NewTable("t"), "code")
	c := Concat("X-", plain)
	assertSQL(t, Postgres(), c, `($1 || "t"."code")`, "X-")
	assertSQL(t, SQLite(), c, `(? || "t"."code")`, "X-")
}

// TestStringContainsFamily verifies Contains, StartsWith, and EndsWith wrap the
// literal text in the appropriate wildcards and render an explicit ESCAPE
// clause on both dialects.
func TestStringContainsFamily(t *testing.T) {
	contains := Book.Title.Contains("Go")
	assertSQL(t, Postgres(), contains, `"book"."title" LIKE $1 ESCAPE E'\\'`, "%Go%")
	assertSQL(t, SQLite(), contains, `"book"."title" LIKE ? ESCAPE '\'`, "%Go%")

	starts := Book.Title.StartsWith("The")
	assertSQL(t, Postgres(), starts, `"book"."title" LIKE $1 ESCAPE E'\\'`, "The%")
	assertSQL(t, SQLite(), starts, `"book"."title" LIKE ? ESCAPE '\'`, "The%")

	ends := Book.Title.EndsWith("Language")
	assertSQL(t, Postgres(), ends, `"book"."title" LIKE $1 ESCAPE E'\\'`, "%Language")
	assertSQL(t, SQLite(), ends, `"book"."title" LIKE ? ESCAPE '\'`, "%Language")
}

// TestStringContainsEscapesWildcards verifies the literal text has LIKE
// wildcard characters and the escape character itself escaped before binding,
// so the text always matches itself.
func TestStringContainsEscapesWildcards(t *testing.T) {
	c := Book.Title.Contains(`50%_off\now`)
	assertSQL(t, Postgres(), c, `"book"."title" LIKE $1 ESCAPE E'\\'`, `%50\%\_off\\now%`)
	assertSQL(t, SQLite(), c, `"book"."title" LIKE ? ESCAPE '\'`, `%50\%\_off\\now%`)
}

// TestStringSubstring verifies both substring forms render SUBSTR with bound
// integer positions on both dialects.
func TestStringSubstring(t *testing.T) {
	span := Book.Title.Substring(5, 2)
	assertSQL(t, Postgres(), span, `SUBSTR("book"."title", $1, $2)`, int32(5), int32(2))
	assertSQL(t, SQLite(), span, `SUBSTR("book"."title", ?, ?)`, int32(5), int32(2))

	from := Book.Title.SubstringFrom(5)
	assertSQL(t, Postgres(), from, `SUBSTR("book"."title", $1)`, int32(5))
	assertSQL(t, SQLite(), from, `SUBSTR("book"."title", ?)`, int32(5))
}

// TestStringReplace verifies Replace renders the portable REPLACE function
// binding the search and replacement texts.
func TestStringReplace(t *testing.T) {
	r := Book.Title.Replace("Programming", "Coding")
	assertSQL(t, Postgres(), r, `REPLACE("book"."title", $1, $2)`, "Programming", "Coding")
	assertSQL(t, SQLite(), r, `REPLACE("book"."title", ?, ?)`, "Programming", "Coding")
}

// TestStringPosition verifies Position renders STRPOS on PostgreSQL and INSTR
// on SQLite, and that the result composes as an ordinary integer field.
func TestStringPosition(t *testing.T) {
	p := Book.Title.Position("Go")
	assertSQL(t, Postgres(), p, `STRPOS("book"."title", $1)`, "Go")
	assertSQL(t, SQLite(), p, `INSTR("book"."title", ?)`, "Go")

	cond := Book.Title.Position("Go").GT(0)
	assertSQL(t, Postgres(), cond, `STRPOS("book"."title", $1) > $2`, "Go", int64(0))
}
