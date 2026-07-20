package gooq

import "testing"

// TestTemporalExtract verifies each component extraction renders EXTRACT on
// PostgreSQL and STRFTIME on SQLite, both cast to an integer.
func TestTemporalExtract(t *testing.T) {
	tests := []struct {
		name       string
		expr       Field[int64]
		wantPG     string
		wantSQLite string
	}{
		{"year", Book.CreatedAt.Year(),
			`CAST(EXTRACT(YEAR FROM "book"."created_at") AS INTEGER)`,
			`CAST(STRFTIME('%Y', "book"."created_at") AS INTEGER)`},
		{"month", Book.CreatedAt.Month(),
			`CAST(EXTRACT(MONTH FROM "book"."created_at") AS INTEGER)`,
			`CAST(STRFTIME('%m', "book"."created_at") AS INTEGER)`},
		{"day", Book.CreatedAt.Day(),
			`CAST(EXTRACT(DAY FROM "book"."created_at") AS INTEGER)`,
			`CAST(STRFTIME('%d', "book"."created_at") AS INTEGER)`},
		{"hour", Book.CreatedAt.Hour(),
			`CAST(EXTRACT(HOUR FROM "book"."created_at") AS INTEGER)`,
			`CAST(STRFTIME('%H', "book"."created_at") AS INTEGER)`},
		{"minute", Book.CreatedAt.Minute(),
			`CAST(EXTRACT(MINUTE FROM "book"."created_at") AS INTEGER)`,
			`CAST(STRFTIME('%M', "book"."created_at") AS INTEGER)`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertSQL(t, Postgres(), tc.expr, tc.wantPG)
			assertSQL(t, SQLite(), tc.expr, tc.wantSQLite)
		})
	}
}

// TestTemporalExtractSecond verifies the SECOND extraction floors the
// PostgreSQL value, keeping both dialects on the same whole-second result.
func TestTemporalExtractSecond(t *testing.T) {
	second := Book.CreatedAt.Second()
	assertSQL(t, Postgres(), second, `CAST(FLOOR(EXTRACT(SECOND FROM "book"."created_at")) AS INTEGER)`)
	assertSQL(t, SQLite(), second, `CAST(STRFTIME('%S', "book"."created_at") AS INTEGER)`)
}

// TestTemporalAdd verifies calendar arithmetic renders MAKE_INTERVAL on
// PostgreSQL, binding the count, and DATETIME on SQLite, binding the whole
// modifier string.
func TestTemporalAdd(t *testing.T) {
	tests := []struct {
		name       string
		expr       node
		wantPG     string
		pgArg      any
		wantSQLite string
		sqliteArg  any
	}{
		{"add years", Book.CreatedAt.AddYears(2),
			`("book"."created_at" + MAKE_INTERVAL(years => $1))`, int32(2),
			`DATETIME("book"."created_at", ?)`, "+2 years"},
		{"add months", Book.CreatedAt.AddMonths(-1),
			`("book"."created_at" + MAKE_INTERVAL(months => $1))`, int32(-1),
			`DATETIME("book"."created_at", ?)`, "-1 months"},
		{"add days", Book.CreatedAt.AddDays(7),
			`("book"."created_at" + MAKE_INTERVAL(days => $1))`, int32(7),
			`DATETIME("book"."created_at", ?)`, "+7 days"},
		{"add hours", Book.CreatedAt.AddHours(12),
			`("book"."created_at" + MAKE_INTERVAL(hours => $1))`, int32(12),
			`DATETIME("book"."created_at", ?)`, "+12 hours"},
		{"add minutes", Book.CreatedAt.AddMinutes(30),
			`("book"."created_at" + MAKE_INTERVAL(mins => $1))`, int32(30),
			`DATETIME("book"."created_at", ?)`, "+30 minutes"},
		{"add seconds", Book.CreatedAt.AddSeconds(-90),
			`("book"."created_at" + MAKE_INTERVAL(secs => $1))`, int32(-90),
			`DATETIME("book"."created_at", ?)`, "-90 seconds"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertSQL(t, Postgres(), tc.expr, tc.wantPG, tc.pgArg)
			assertSQL(t, SQLite(), tc.expr, tc.wantSQLite, tc.sqliteArg)
		})
	}
}

// TestTemporalAddComposesWithComparisons verifies the arithmetic result is an
// ordinary Field[time.Time] usable as a comparison operand.
func TestTemporalAddComposesWithComparisons(t *testing.T) {
	cond := Book.CreatedAt.AddDays(1).GTField(Book.CreatedAt)
	assertSQL(t, Postgres(), cond,
		`("book"."created_at" + MAKE_INTERVAL(days => $1)) > "book"."created_at"`, int32(1))
	assertSQL(t, SQLite(), cond,
		`DATETIME("book"."created_at", ?) > "book"."created_at"`, "+1 days")
}

// TestCurrentTimestampAndDate verifies the standard SQL current value keywords
// render identically on both dialects and bind no arguments.
func TestCurrentTimestampAndDate(t *testing.T) {
	assertSQL(t, Postgres(), CurrentTimestamp(), `CURRENT_TIMESTAMP`)
	assertSQL(t, SQLite(), CurrentTimestamp(), `CURRENT_TIMESTAMP`)
	assertSQL(t, Postgres(), CurrentDate(), `CURRENT_DATE`)
	assertSQL(t, SQLite(), CurrentDate(), `CURRENT_DATE`)
}

// TestTemporalFieldAliasAndOrder verifies the refined temporal field keeps the
// generic field behaviors: aliasing and ordering.
func TestTemporalFieldAliasAndOrder(t *testing.T) {
	sql, args, err := Select2(Book.Title, Book.CreatedAt.Year().As("published_year")).
		From(Book).
		OrderBy(Book.CreatedAt.Desc()).
		SQLFor(Postgres())
	if err != nil {
		t.Fatalf("SQLFor: %v", err)
	}
	want := `SELECT "book"."title", CAST(EXTRACT(YEAR FROM "book"."created_at") AS INTEGER) AS "published_year" ` +
		`FROM "book" ORDER BY "book"."created_at" DESC`
	if sql != want {
		t.Errorf("sql = %q, want %q", sql, want)
	}
	if len(args) != 0 {
		t.Errorf("args = %v, want none", args)
	}
}
