package gooq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"
)

type customJSONTags []string

func (t *customJSONTags) Scan(src any) error {
	switch v := src.(type) {
	case string:
		return json.Unmarshal([]byte(v), t)
	case []byte:
		return json.Unmarshal(v, t)
	default:
		return errors.New("unsupported")
	}
}

type reviewCents int64

var reviewCentsConv = ConverterFuncs[float64, reviewCents]{
	FromFunc: func(d float64) (reviewCents, error) { return reviewCents(math.Round(d * 100)), nil },
	ToFunc:   func(c reviewCents) (float64, error) { return float64(c) / 100.0, nil },
}

func TestMR04ReviewRegressions(t *testing.T) {
	tbl := NewTable("items")
	price := NewNumericField[float64](tbl, "price")
	priceCents := ConvertedField(price, reviewCentsConv)

	// Finding 1: Typed inserts must run Converter.To (and ArrayField binder).
	insSQL, insArgs, err := InsertInto(tbl).Columns1(priceCents).Values(reviewCents(3999)).SQL()
	if err != nil {
		t.Fatalf("Insert Columns1(converted) err: %v", err)
	}
	if insSQL != `INSERT INTO "items" ("price") VALUES ($1)` || len(insArgs) != 1 || insArgs[0] != 39.99 {
		t.Fatalf("Insert converted: sql=%q args=%#v", insSQL, insArgs)
	}
	tags := NewArrayField[string](tbl, "tags")
	arrInsSQL, arrInsArgs, err := InsertInto(tbl).Columns1(tags).Values([]string{"a", "b"}).SQL()
	if err != nil || arrInsSQL != `INSERT INTO "items" ("tags") VALUES (ARRAY[CAST($1 AS TEXT), CAST($2 AS TEXT)])` || len(arrInsArgs) != 2 {
		t.Fatalf("Insert ArrayField: sql=%q args=%#v err=%v", arrInsSQL, arrInsArgs, err)
	}

	// Finding 2: Inline PostgreSQL string with backslashes uses E'...' syntax.
	pgBackslash, _, err := Select1(Inline(`a\nb\'c`)).SQLFor(Postgres())
	if err != nil {
		t.Fatalf("Inline backslash PG err: %v", err)
	}
	if pgBackslash != `SELECT E'a\\nb\\''c'` {
		t.Fatalf("PG inline backslash = %q, want E'a\\\\nb\\\\''c'", pgBackslash)
	}
	liteBackslash, _, err := Select1(Inline(`a\nb'c`)).SQLFor(SQLite())
	if err != nil || liteBackslash != `SELECT 'a\nb''c'` {
		t.Fatalf("SQLite inline backslash = %q err=%v", liteBackslash, err)
	}

	// Finding 3: SQLInlined respects statement's bound dialect.
	inlinedLite, err := SQLInlined(Select1(Val([]byte{0x01, 0xab})).Using(SQLite()))
	if err != nil || inlinedLite != `SELECT X'01ab'` {
		t.Fatalf("SQLInlined bound SQLite = %q err=%v", inlinedLite, err)
	}

	// Finding 4: ConvertedField preserves Converter.From in FetchInto, Nullable, and ExprOf.
	resetFake()
	db := openFakeDB()
	defer db.Close()

	queueRows([]string{"price"}, []driver.Value{39.99})
	type priceRow struct {
		Price reviewCents `db:"price"`
	}
	mapped, err := Select1(priceCents.As("price")).From(tbl).FetchSingleInto[priceRow](context.Background(), db)
	if err != nil || mapped.Price != 3999 {
		t.Fatalf("FetchSingleInto converted = (%+v, %v)", mapped, err)
	}

	queueRows([]string{"price"}, []driver.Value{39.99}, []driver.Value{nil})
	nullRows, err := Select1(Nullable(priceCents)).From(tbl).Fetch(context.Background(), db)
	if err != nil || len(nullRows) != 2 || !nullRows[0].V1.Valid || nullRows[0].V1.V != 3999 || nullRows[1].V1.Valid {
		t.Fatalf("Nullable(converted) = (%+v, %v)", nullRows, err)
	}

	queueRows([]string{"price"}, []driver.Value{12.34})
	exprRow, err := Select1(ExprOf(priceCents).As("price")).From(tbl).FetchSingle(context.Background(), db)
	if err != nil || exprRow.V1 != 1234 {
		t.Fatalf("ExprOf(converted).As = (%+v, %v)", exprRow, err)
	}

	// Finding 5: User-defined slice sql.Scanner is preserved (not hijacked by PG array parser).
	jsonTagsCol := NewField[customJSONTags](tbl, "tags_json")
	queueRows([]string{"tags_json"}, []driver.Value{`["go","sql"]`})
	tagRow, err := Select1(jsonTagsCol).From(tbl).FetchSingle(context.Background(), db)
	if err != nil || !reflect.DeepEqual(tagRow.V1, customJSONTags{"go", "sql"}) {
		t.Fatalf("customJSONTags scan = (%#v, %v)", tagRow, err)
	}

	// Finding 6: Array[uint8] scans PG array literal into []uint8, while BYTEA keeps raw bytes.
	queueRows([]string{"arr"}, []driver.Value{`{1,2,255}`})
	u8Row, err := Select1(Array(uint8(1), uint8(2), uint8(255))).FetchSingle(context.Background(), db)
	if err != nil || !reflect.DeepEqual(u8Row.V1, []uint8{1, 2, 255}) {
		t.Fatalf("Array[uint8] scan = (%#v, %v)", u8Row, err)
	}
	rawBytesCol := NewField[[]byte](tbl, "blob")
	queueRows([]string{"blob"}, []driver.Value{[]byte("{1,2}")})
	blobRow, err := Select1(rawBytesCol).From(tbl).FetchSingle(context.Background(), db)
	if err != nil || string(blobRow.V1) != "{1,2}" {
		t.Fatalf("BYTEA scan = (%q, %v)", blobRow.V1, err)
	}

	// Finding 7: AliasAs before covariant op must NOT emit AS inside SUBSTR.
	subSQL, _, err := Select1(Book.Title.AliasAs("t").Substring(1, 2)).From(Book).SQL()
	if err != nil || subSQL != `SELECT SUBSTR("book"."title", $1, $2) FROM "book"` {
		t.Fatalf("AliasAs before Substring = %q err=%v", subSQL, err)
	}
	subAliasedSQL, _, err := Select1(Book.Title.AliasAs("t").Substring(1, 2).AliasAs("p")).From(Book).SQL()
	if err != nil || subAliasedSQL != `SELECT SUBSTR("book"."title", $1, $2) AS "p" FROM "book"` {
		t.Fatalf("AliasAs before and after Substring = %q err=%v", subAliasedSQL, err)
	}

	// Finding 8: SQLite rejects StringAgg.Distinct(); windowing rejects DISTINCT / ORDER BY / WITHIN GROUP.
	if _, _, err := Select1(StringAgg(Book.Title, ",").Distinct()).From(Book).SQLFor(SQLite()); !errors.Is(err, ErrDistinctAggUnsupported) {
		t.Fatalf("SQLite StringAgg.Distinct expected ErrDistinctAggUnsupported, got %v", err)
	}
	for _, expr := range []node{
		StringAgg(Book.Title, ",").Distinct().Over().End(),
		StringAgg(Book.Title, ",").OrderBy(Book.Title.Asc()).Over().End(),
		CountDistinct(Book.ID).Over().End(),
		WithinGroup[float64]("PERCENTILE_CONT", []AnyField{Val(0.5)}, Book.Price.Asc()).Over().End(),
	} {
		b := newBuilder(Postgres())
		expr.render(b)
		if _, _, err := b.result(); !errors.Is(err, ErrWindowAggModifierUnsupported) {
			t.Fatalf("windowed modifier expected ErrWindowAggModifierUnsupported, got %v", err)
		}
	}

	// Finding 9: Typed-nil driver.Valuer renders NULL without panicking.
	var nilNullStr *sql.NullString
	inlinedNilValuer, err := SQLInlined(Select1(Val(nilNullStr)))
	if err != nil || inlinedNilValuer != `SELECT NULL` {
		t.Fatalf("typed-nil driver.Valuer = %q err=%v", inlinedNilValuer, err)
	}

	// Finding 10: Custom PostgreSQL array element type via NewArrayFieldOf / ArrayOf.
	type bookStatus string
	states := NewArrayFieldOf[bookStatus](tbl, "states", "book_status")
	stSQL, stArgs, err := Select1(states).From(tbl).
		Where(states.ArrayContains(bookStatus("draft"))).
		And(states.NE([]bookStatus{})).
		SQLFor(Postgres())
	wantSt := `SELECT "items"."states" FROM "items" WHERE (("items"."states" @> ARRAY[CAST($1 AS book_status)]) AND ("items"."states" <> ARRAY[]::book_status[]))`
	if err != nil || stSQL != wantSt || len(stArgs) != 1 {
		t.Fatalf("custom array elem type: sql=%q args=%v err=%v", stSQL, stArgs, err)
	}

	// Finding 11: Constructed arrays copy caller slice defensively.
	caller := []string{"before"}
	qArr := Select1(Array(caller...))
	condContains := tags.ArrayContains(caller...)
	caller[0] = "after"
	_, a1, err := qArr.SQL()
	if err != nil || a1[0] != "before" {
		t.Fatalf("Array retained caller slice: %v err=%v", a1, err)
	}
	_, a2, err := Select1(tags).From(tbl).Where(condContains).SQL()
	if err != nil || a2[0] != "before" {
		t.Fatalf("ArrayContains retained caller slice: %v err=%v", a2, err)
	}
}
