package gooq

import "testing"

// TestJSONGetAttribute verifies the object attribute accessors render the
// "->" and "->>" operators with the key bound, identically on both dialects.
func TestJSONGetAttribute(t *testing.T) {
	asJSON := Book.Attributes.GetAttribute("format")
	assertSQL(t, Postgres(), asJSON, `("book"."attributes" -> $1)`, "format")
	assertSQL(t, SQLite(), asJSON, `("book"."attributes" -> ?)`, "format")

	asText := Book.Attributes.GetAttributeAsText("format")
	assertSQL(t, Postgres(), asText, `("book"."attributes" ->> $1)`, "format")
	assertSQL(t, SQLite(), asText, `("book"."attributes" ->> ?)`, "format")
}

// TestJSONGetElement verifies the array element accessors render the "->" and
// "->>" operators with the index bound and cast to INTEGER, which pins the
// operators' integer overload on PostgreSQL.
func TestJSONGetElement(t *testing.T) {
	asJSON := Book.Attributes.GetElement(0)
	assertSQL(t, Postgres(), asJSON, `("book"."attributes" -> CAST($1 AS INTEGER))`, int32(0))
	assertSQL(t, SQLite(), asJSON, `("book"."attributes" -> CAST(? AS INTEGER))`, int32(0))

	asText := Book.Attributes.GetElementAsText(2)
	assertSQL(t, Postgres(), asText, `("book"."attributes" ->> CAST($1 AS INTEGER))`, int32(2))
	assertSQL(t, SQLite(), asText, `("book"."attributes" ->> CAST(? AS INTEGER))`, int32(2))
}

// TestJSONAccessChaining verifies attribute and element accessors chain into a
// nested document path, each step parenthesized around the previous one.
func TestJSONAccessChaining(t *testing.T) {
	nested := Book.Attributes.GetAttribute("languages").GetElementAsText(0)
	assertSQL(t, Postgres(), nested,
		`(("book"."attributes" -> $1) ->> CAST($2 AS INTEGER))`, "languages", int32(0))
	assertSQL(t, SQLite(), nested,
		`(("book"."attributes" -> ?) ->> CAST(? AS INTEGER))`, "languages", int32(0))
}

// TestJSONTextResultComposes verifies the text accessor result is an ordinary
// Field[string] usable in comparisons, and that the JSON field itself keeps the
// generic field behaviors such as IsNull.
func TestJSONTextResultComposes(t *testing.T) {
	cond := Book.Attributes.GetAttributeAsText("format").EQ("paperback")
	assertSQL(t, Postgres(), cond,
		`("book"."attributes" ->> $1) = $2`, "format", "paperback")
	assertSQL(t, SQLite(), cond,
		`("book"."attributes" ->> ?) = ?`, "format", "paperback")

	assertSQL(t, Postgres(), Book.Attributes.IsNull(), `"book"."attributes" IS NULL`)
}
