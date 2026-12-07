package gooq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestJSONBOperators(t *testing.T) {
	tbl := NewTable("docs")
	meta := NewJSONField(tbl, "meta")
	nullMeta := NewNullJSONField(tbl, "opt_meta")

	cases := []struct {
		name     string
		expr     node
		wantSQL  string
		wantArgs int
	}{
		{"Contains", meta.Contains(json.RawMessage(`{"a":1}`)), `("docs"."meta" @> CAST($1 AS JSONB))`, 1},
		{"Contains nil", meta.Contains(nil), `("docs"."meta" @> CAST($1 AS JSONB))`, 1},
		{"ContainedBy", meta.ContainedBy(json.RawMessage(`{"a":1,"b":2}`)), `("docs"."meta" <@ CAST($1 AS JSONB))`, 1},
		{"HasKey", meta.HasKey("a"), `("docs"."meta" ? $1)`, 1},
		{"HasAnyKey", meta.HasAnyKey("a", "b"), `("docs"."meta" ?| ARRAY[$1, $2]::text[])`, 2},
		{"HasAnyKey empty", meta.HasAnyKey(), `("docs"."meta" ?| ARRAY[]::text[])`, 0},
		{"HasAllKeys", meta.HasAllKeys("a", "b"), `("docs"."meta" ?& ARRAY[$1, $2]::text[])`, 2},
		{"ConcatJSON", meta.ConcatJSON(json.RawMessage(`{"c":3}`)), `("docs"."meta" || CAST($1 AS JSONB))`, 1},
		{"DeleteKey", meta.DeleteKey("old"), `("docs"."meta" - $1)`, 1},
		{"ExtractPath", meta.ExtractPath("a", "b"), `("docs"."meta" #> ARRAY[$1, $2]::text[])`, 2},
		{"ExtractPathText", meta.ExtractPathText("a", "b"), `("docs"."meta" #>> ARRAY[$1, $2]::text[])`, 2},
		{"NullJSON Contains", nullMeta.Contains(json.RawMessage(`{}`)), `("docs"."opt_meta" @> CAST($1 AS JSONB))`, 1},
		{"NullJSON ContainedBy", nullMeta.ContainedBy(json.RawMessage(`{}`)), `("docs"."opt_meta" <@ CAST($1 AS JSONB))`, 1},
		{"NullJSON HasKey", nullMeta.HasKey("k"), `("docs"."opt_meta" ? $1)`, 1},
		{"NullJSON HasAnyKey", nullMeta.HasAnyKey("k"), `("docs"."opt_meta" ?| ARRAY[$1]::text[])`, 1},
		{"NullJSON HasAllKeys", nullMeta.HasAllKeys("k"), `("docs"."opt_meta" ?& ARRAY[$1]::text[])`, 1},
		{"NullJSON ConcatJSON", nullMeta.ConcatJSON(json.RawMessage(`{}`)), `("docs"."opt_meta" || CAST($1 AS JSONB))`, 1},
		{"NullJSON DeleteKey", nullMeta.DeleteKey("k"), `("docs"."opt_meta" - $1)`, 1},
		{"NullJSON ExtractPath", nullMeta.ExtractPath("a"), `("docs"."opt_meta" #> ARRAY[$1]::text[])`, 1},
		{"NullJSON ExtractPathText", nullMeta.ExtractPathText("a"), `("docs"."opt_meta" #>> ARRAY[$1]::text[])`, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, args := renderNode(Postgres(), tc.expr)
			if got != tc.wantSQL || len(args) != tc.wantArgs {
				t.Fatalf("PG: got %q (%d args), want %q (%d args)", got, len(args), tc.wantSQL, tc.wantArgs)
			}
			b := newBuilder(SQLite())
			tc.expr.render(b)
			if _, _, err := b.result(); !errors.Is(err, ErrJSONBOpUnsupported) {
				t.Fatalf("SQLite: expected ErrJSONBOpUnsupported, got %v", err)
			}
		})
	}
}

func TestPGArrayFieldAndScanner(t *testing.T) {
	tbl := NewTable("posts")
	tags := NewArrayField[string](tbl, "tags")
	nums := NewArrayField[int64](tbl, "nums")

	cases := []struct {
		name     string
		expr     node
		wantSQL  string
		wantArgs int
	}{
		{"ArrayContains", tags.ArrayContains("go", "sql"), `("posts"."tags" @> ARRAY[CAST($1 AS TEXT), CAST($2 AS TEXT)])`, 2},
		{"ArrayContainedBy empty", tags.ArrayContainedBy(), `("posts"."tags" <@ ARRAY[]::TEXT[])`, 0},
		{"ArrayOverlaps int64", nums.ArrayOverlaps(1, 2), `("posts"."nums" && ARRAY[CAST($1 AS BIGINT), CAST($2 AS BIGINT)])`, 2},
		{"ArrayLength", tags.ArrayLength(), `ARRAY_LENGTH("posts"."tags", 1)`, 0},
		{"Cardinality", tags.Cardinality(), `CARDINALITY("posts"."tags")`, 0},
		{"Any", tags.Any("go"), `($1 = ANY("posts"."tags"))`, 1},
		{"All", nums.All(7), `($1 = ALL("posts"."nums"))`, 1},
		{"EQ non-empty", tags.EQ([]string{"a", "b"}), `("posts"."tags" = ARRAY[CAST($1 AS TEXT), CAST($2 AS TEXT)])`, 2},
		{"NE empty", nums.NE([]int64{}), `("posts"."nums" <> ARRAY[]::BIGINT[])`, 0},
		{"IsDistinctFrom nil", tags.IsDistinctFrom(nil), `("posts"."tags" IS DISTINCT FROM NULL)`, 0},
		{"IsNotDistinctFrom", tags.IsNotDistinctFrom([]string{"x"}), `("posts"."tags" IS NOT DISTINCT FROM ARRAY[CAST($1 AS TEXT)])`, 1},
		{"In", tags.In([]string{"a"}, []string{"b"}), `"posts"."tags" IN (ARRAY[CAST($1 AS TEXT)], ARRAY[CAST($2 AS TEXT)])`, 2},
		{"NotIn", tags.NotIn([]string{"z"}), `"posts"."tags" NOT IN (ARRAY[CAST($1 AS TEXT)])`, 1},
		{"Array literal", Array("a", "b").AliasAs("arr"), `ARRAY[CAST($1 AS TEXT), CAST($2 AS TEXT)]`, 2},
		{"ArrayAgg", ArrayAgg(Book.Title), `ARRAY_AGG("book"."title")`, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, args := renderNode(Postgres(), tc.expr)
			if got != tc.wantSQL || len(args) != tc.wantArgs {
				t.Fatalf("PG: got %q (%d args), want %q (%d args)", got, len(args), tc.wantSQL, tc.wantArgs)
			}
			b := newBuilder(SQLite())
			tc.expr.render(b)
			if _, _, err := b.result(); !errors.Is(err, ErrArrayUnsupported) {
				t.Fatalf("SQLite: expected ErrArrayUnsupported, got %v", err)
			}
		})
	}

	// Set & Update rendering.
	updSQL, updArgs, err := Update(tbl).Set(tags.Set([]string{"a", "b"})).Set(nums.Set(nil)).SQL()
	if err != nil || updSQL != `UPDATE "posts" SET "tags" = ARRAY[CAST($1 AS TEXT), CAST($2 AS TEXT)], "nums" = NULL` || len(updArgs) != 2 {
		t.Fatalf("Update arrays: sql=%q args=%v err=%v", updSQL, updArgs, err)
	}
	if _, _, err := Select1(ArrayAgg[string](nil)).From(Book).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("ArrayAgg(nil) err = %v", err)
	}

	// Scan PostgreSQL text array literals via fakeDB.
	resetFake()
	db := openFakeDB()
	defer db.Close()

	queueRows([]string{"tags", "nums", "flags", "opt_tags"},
		[]driver.Value{`{go,"hello, world","a\"b\\c","NULL",""}`, `{10,20,30}`, `{t,f}`, `{x,y}`},
		[]driver.Value{`{}`, nil, []byte(`{t}`), nil},
	)

	flags := NewArrayField[bool](tbl, "flags")
	optTags := Nullable(tags.As("opt_tags"))
	rows, err := Select4(tags, nums, flags, optTags).From(tbl).Fetch(context.Background(), db)
	if err != nil {
		t.Fatalf("array Fetch error: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	wantTags0 := []string{"go", "hello, world", `a"b\c`, "NULL", ""}
	if !reflect.DeepEqual(rows[0].V1, wantTags0) {
		t.Fatalf("row0 tags = %#v, want %#v", rows[0].V1, wantTags0)
	}
	if !reflect.DeepEqual(rows[0].V2, []int64{10, 20, 30}) {
		t.Fatalf("row0 nums = %#v", rows[0].V2)
	}
	if !reflect.DeepEqual(rows[0].V3, []bool{true, false}) {
		t.Fatalf("row0 flags = %#v", rows[0].V3)
	}
	if !rows[0].V4.Valid || !reflect.DeepEqual(rows[0].V4.V, []string{"x", "y"}) {
		t.Fatalf("row0 opt_tags = %#v", rows[0].V4)
	}
	if rows[1].V1 == nil || len(rows[1].V1) != 0 {
		t.Fatalf("row1 empty tags should be empty non-nil slice, got %#v", rows[1].V1)
	}
	if rows[1].V2 != nil || !reflect.DeepEqual(rows[1].V3, []bool{true}) || rows[1].V4.Valid {
		t.Fatalf("unexpected row1: %+v", rows[1])
	}

	// Malformed array literals must fail cleanly.
	for _, bad := range []string{"", "abc", "{a,}", "{a,,b}", `{"unterminated`, `{"bad\`, `{"a"x}`} {
		if _, err := parsePGArrayText(bad); err == nil {
			t.Fatalf("parsePGArrayText(%q) unexpectedly succeeded", bad)
		}
	}
	var nullElems []sql.Null[string]
	if err := wrapPGArrayScanTarget(&nullElems).Scan(`{a,NULL,b}`); err != nil {
		t.Fatalf("nullable element scan err: %v", err)
	}
	if len(nullElems) != 3 || !nullElems[0].Valid || nullElems[1].Valid || !nullElems[2].Valid {
		t.Fatalf("unexpected nullElems: %+v", nullElems)
	}
	var wrongSrc []string
	if err := wrapPGArrayScanTarget(&wrongSrc).Scan(12345); err == nil {
		t.Fatalf("expected error scanning int into []string")
	}
}

type emailAddr struct {
	Local  string
	Domain string
}

func TestConvertedField_EndToEnd(t *testing.T) {
	tbl := NewTable("users")
	rawEmail := NewStringField(tbl, "email")
	conv := ConverterFuncs[string, emailAddr]{
		FromFunc: func(s string) (emailAddr, error) {
			local, domain, ok := strings.Cut(s, "@")
			if !ok {
				return emailAddr{}, errors.New("invalid email")
			}
			return emailAddr{Local: local, Domain: domain}, nil
		},
		ToFunc: func(e emailAddr) (string, error) {
			if e.Local == "" || e.Domain == "" {
				return "", errors.New("incomplete email")
			}
			return e.Local + "@" + e.Domain, nil
		},
	}

	email := ConvertedField(rawEmail, conv)
	ada := emailAddr{Local: "ada", Domain: "example.com"}
	grace := emailAddr{Local: "grace", Domain: "example.com"}

	// Predicates and assignments convert U -> DB.
	q := Select1(email.As("addr")).From(tbl).
		Where(email.EQ(ada)).
		And(email.In(ada, grace)).
		And(email.NotIn(grace)).
		And(email.Between(ada, grace)).
		And(email.NotBetween(ada, grace)).
		And(email.IsDistinctFrom(grace)).
		And(email.IsNotDistinctFrom(ada)).
		And(email.NE(grace)).
		And(email.GT(ada)).
		And(email.LT(grace)).
		And(email.GE(ada)).
		And(email.LE(grace)).
		And(email.EQField(email)).
		And(email.NEField(email)).
		And(email.GTField(email)).
		And(email.LTField(email)).
		And(email.GEField(email)).
		And(email.LEField(email)).
		And(email.IsDistinctFromField(email)).
		And(email.IsNotDistinctFromField(email)).
		And(email.BetweenField(email, email)).
		And(email.NotBetweenField(email, email)).
		And(email.IsNotNull()).
		And(email.IsNull().Not()).
		And(email.InSubquery(Select1(email).From(tbl))).
		And(email.NotInSubquery(Select1(email).From(tbl))).
		And(email.InTypedSubquery(Select1(email).From(tbl))).
		And(email.NotInTypedSubquery(Select1(email).From(tbl))).
		OrderBy(email.Asc(), email.Desc())
	_, args, err := q.SQL()
	if err != nil {
		t.Fatalf("ConvertedField query SQL err: %v", err)
	}
	if args[0] != "ada@example.com" {
		t.Fatalf("expected converted bind arg, got %#v", args[0])
	}

	updSQL, updArgs, err := Update(tbl).
		Set(email.Set(ada)).
		Set(email.SetField(email)).
		Set(email.SetNull()).
		Set(email.SetDefault()).
		Set(email.SetSubquery(Select1(email).From(tbl))).
		SQL()
	if err != nil || updArgs[0] != "ada@example.com" {
		t.Fatalf("ConvertedField Update: sql=%s args=%v err=%v", updSQL, updArgs, err)
	}

	// Scan conversion end-to-end via Select1, dynamic Select, and Returning1.
	resetFake()
	db := openFakeDB()
	defer db.Close()

	queueRows([]string{"addr"}, []driver.Value{"ada@example.com"})
	row, err := Select1(email.As("addr")).From(tbl).FetchSingle(context.Background(), db)
	if err != nil || row.V1 != ada {
		t.Fatalf("Select1 converted = (%+v, %v)", row, err)
	}

	queueRows([]string{"email"}, []driver.Value{"grace@example.com"})
	dynRow, err := Select(email).From(tbl).FetchSingle(context.Background(), db)
	if err != nil {
		t.Fatalf("dynamic Select converted err: %v", err)
	}
	gotGrace, err := dynRow.Field(email)
	if err != nil || gotGrace != grace {
		t.Fatalf("Record.Field(converted) = (%+v, %v)", gotGrace, err)
	}

	queueRows([]string{"email"}, []driver.Value{"ada@example.com"})
	retRow, err := InsertInto(tbl).Set(email.Set(ada)).Returning1(email).FetchSingle(context.Background(), db)
	if err != nil || retRow.V1 != ada {
		t.Fatalf("Returning1 converted = (%+v, %v)", retRow, err)
	}

	// Error propagation from To / From / nil guards.
	if _, _, err := Select1(email).From(tbl).Where(email.EQ(emailAddr{})).SQL(); err == nil {
		t.Fatalf("expected To error on incomplete email")
	}
	queueRows([]string{"email"}, []driver.Value{"not-an-email"})
	if _, err := Select1(email).From(tbl).FetchSingle(context.Background(), db); err == nil {
		t.Fatalf("expected From error on invalid email")
	}
	if _, _, err := Select1(ConvertedField[string, emailAddr](nil, conv)).From(tbl).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("nil field err = %v", err)
	}
	if _, _, err := Select1(ConvertedField[string, emailAddr](rawEmail, nil)).From(tbl).SQL(); !errors.Is(err, ErrNilConverter) {
		t.Fatalf("nil converter err = %v", err)
	}
	var emptyConv ConverterFuncs[string, emailAddr]
	if _, err := emptyConv.From("a@b"); !errors.Is(err, ErrNilConverter) {
		t.Fatalf("empty FromFunc err = %v", err)
	}
	if _, err := emptyConv.To(ada); !errors.Is(err, ErrNilConverter) {
		t.Fatalf("empty ToFunc err = %v", err)
	}
}

func TestSQLTypeAndCastType(t *testing.T) {
	c1 := CastType(Book.Price, SQLInt8)
	var _ Expr[int64] = c1
	pg1, _, err := Select1(c1).From(Book).SQLFor(Postgres())
	if err != nil || pg1 != `SELECT CAST("book"."price" AS BIGINT) FROM "book"` {
		t.Fatalf("PG SQLInt8: %q err=%v", pg1, err)
	}
	lite1, _, err := Select1(c1).From(Book).SQLFor(SQLite())
	if err != nil || lite1 != `SELECT CAST("book"."price" AS INTEGER) FROM "book"` {
		t.Fatalf("SQLite SQLInt8: %q err=%v", lite1, err)
	}

	// Go 1.27 Expr[T].CastType[U].
	c2 := ExprOf(Book.Title).CastType(SQLUUID)
	pg2, _, err := Select1(c2).From(Book).SQLFor(Postgres())
	if err != nil || pg2 != `SELECT CAST("book"."title" AS UUID) FROM "book"` {
		t.Fatalf("PG SQLUUID: %q err=%v", pg2, err)
	}
	lite2, _, err := Select1(c2).From(Book).SQLFor(SQLite())
	if err != nil || lite2 != `SELECT CAST("book"."title" AS TEXT) FROM "book"` {
		t.Fatalf("SQLite SQLUUID: %q err=%v", lite2, err)
	}

	// CustomSQLType and default fallback.
	custom := CustomSQLType[string]("CITEXT", "")
	if custom.NameFor(Postgres()) != "CITEXT" || custom.NameFor(SQLite()) != "CITEXT" {
		t.Fatalf("unexpected custom type names: %q / %q", custom.NameFor(Postgres()), custom.NameFor(SQLite()))
	}
	if SQLFloat8.NameFor(Postgres()) != "DOUBLE PRECISION" || SQLFloat8.NameFor(SQLite()) != "REAL" {
		t.Fatalf("unexpected SQLFloat8 names")
	}

	// Nil and empty type guards.
	if _, _, err := Select1(CastType(nil, SQLText)).From(Book).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("CastType(nil) err = %v", err)
	}
	if _, _, err := Select1(CastType(Book.Title, SQLType[string]{})).From(Book).SQL(); !errors.Is(err, ErrInvalidSQLType) {
		t.Fatalf("CastType empty type err = %v", err)
	}
}
