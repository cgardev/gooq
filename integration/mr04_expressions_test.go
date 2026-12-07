package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/cgardev/gooq"
	"github.com/cgardev/gooq/integration/internal/db"
)

type cents int64

var centsConverter = gooq.ConverterFuncs[float64, cents]{
	FromFunc: func(dollars float64) (cents, error) {
		return cents(math.Round(dollars * 100)), nil
	},
	ToFunc: func(c cents) (float64, error) {
		return float64(c) / 100.0, nil
	},
}

func TestMR04_ExpressionsOnPostgresAndSQLite(t *testing.T) {
	run := func(t *testing.T, ctx context.Context, q gooq.Querier, d gooq.Dialect) {
		// Expr[T].Cast[U], Val, Inline, CaseValue, IsDistinctFrom, BetweenField, InTypedSubquery, TypedScalarSubquery.
		band := gooq.CaseValue[db.BookStatus, string](db.Book.Status).
			When(db.BookStatusInPrint, "available").
			When(db.BookStatusDraft, "draft").
			Else("archived").
			End()

		// Covariant StringField & NumericField chaining.
		upperPrefix := gooq.Upper(db.Book.Title).Substring(1, 3).AliasAs("pfx")
		castPrice := gooq.ExprOf(db.Book.Price).CastType(gooq.SQLInt8).AsExpr("whole_price")
		maxPriceSub := gooq.TypedScalarSubquery(
			gooq.Select1(gooq.Max(db.Book.Price)).From(db.Book),
		)

		rows, err := gooq.Select4(db.Book.Title, upperPrefix, band.As("band"), castPrice).
			From(db.Book).
			Where(db.Book.Price.IsNotDistinctFrom(39.99)).
			And(db.Book.Price.BetweenField(gooq.Val(10.0), maxPriceSub)).
			And(db.Book.AuthorId.InTypedSubquery(gooq.Select1(db.Author.Id).From(db.Author))).
			Using(d).
			Fetch(ctx, q)
		noError(t, "MR04 expressions query", err)
		equal(t, "matched count", len(rows), 1)
		equal(t, "title", rows[0].V1, "The Go Programming Language")
		equal(t, "prefix", rows[0].V2, "THE")
		equal(t, "band", rows[0].V3, "available")
		if rows[0].V4 < 39 || rows[0].V4 > 40 {
			t.Fatalf("unexpected whole_price = %d", rows[0].V4)
		}

		// Inline literal comparison and SQLInlinedFor round-trip.
		inlinedQ := gooq.Select1(db.Book.Id).
			From(db.Book).
			Where(db.Book.Title.EQField(gooq.Inline("The Go Programming Language"))).
			Using(d)
		idRow, err := inlinedQ.FetchSingle(ctx, q)
		noError(t, "Inline literal query", err)
		equal(t, "inline matched id", idRow.V1, bookGo)

		debugSQL, err := gooq.SQLInlinedFor(
			gooq.Select1(db.Book.Id).From(db.Book).Where(db.Book.Price.GT(40.0)),
			d,
		)
		noError(t, "SQLInlinedFor", err)
		rawRows, err := q.QueryContext(ctx, debugSQL)
		noError(t, "execute inlined SQL", err)
		defer rawRows.Close()
		var directID string
		if !rawRows.Next() {
			t.Fatalf("expected 1 row from inlined SQL: %s", debugSQL)
		}
		noError(t, "scan inlined SQL", rawRows.Scan(&directID))
		equal(t, "inlined SQL result", directID, bookC)
	}

	t.Run("postgres", func(t *testing.T) {
		ctx, tx := library(t)
		run(t, ctx, tx, gooq.Postgres())
	})
	t.Run("sqlite", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)
		run(t, ctx, conn, gooq.SQLite())
	})
}

func TestMR04_NullFieldsAndNullableLeftJoin(t *testing.T) {
	run := func(t *testing.T, ctx context.Context, q gooq.Querier, d gooq.Dialect) {
		bookTbl := gooq.NewTable("book")
		nullSubtitle := gooq.NewNullStringField(bookTbl, "subtitle")

		// Update one book to have a non-null subtitle and another to NULL via SetValue.
		_, err := gooq.Update(db.Book).
			Set(nullSubtitle.SetValue(sql.Null[string]{V: "Classic", Valid: true})).
			Where(db.Book.Id.EQ(bookGo)).
			Using(d).
			Execute(ctx, q)
		noError(t, "set valid subtitle", err)

		_, err = gooq.Update(db.Book).
			Set(nullSubtitle.SetValue(sql.Null[string]{})).
			Where(db.Book.Id.EQ(bookC)).
			Using(d).
			Execute(ctx, q)
		noError(t, "set null subtitle", err)

		rows, err := gooq.Select3(db.Book.Id, nullSubtitle, nullSubtitle.CoalesceString("none")).
			From(db.Book).
			Where(db.Book.Id.In(bookGo, bookC)).
			OrderBy(db.Book.Id.Asc()).
			Using(d).
			Fetch(ctx, q)
		noError(t, "select null subtitle", err)
		equal(t, "rows len", len(rows), 2)
		equal(t, "go subtitle valid", rows[0].V2.Valid, true)
		equal(t, "go subtitle value", rows[0].V2.V, "Classic")
		equal(t, "go coalesce", rows[0].V3, "Classic")
		equal(t, "c subtitle valid", rows[1].V2.Valid, false)
		equal(t, "c coalesce", rows[1].V3, "none")

		// Dynamic Select + Record.Field with NullStringField.
		dynRows, err := gooq.Select(db.Book.Id, nullSubtitle).
			From(db.Book).
			Where(db.Book.Id.EQ(bookC)).
			Using(d).
			FetchSingle(ctx, q)
		noError(t, "dynamic select null field", err)
		gotSub, err := dynRows.Field(nullSubtitle)
		noError(t, "Record.Field(nullSubtitle)", err)
		equal(t, "dynamic null valid", gotSub.Valid, false)

		// Nullable() lifting non-null right-side column of a LEFT JOIN.
		// Delete reviews for bookPractice so LEFT JOIN yields NULL rating.
		_, err = gooq.DeleteFrom(db.Review).
			Where(db.Review.BookId.EQ(bookPractice)).
			Using(d).
			Execute(ctx, q)
		noError(t, "delete practice reviews", err)

		optRating := gooq.Nullable(db.Review.Rating)
		joined, err := gooq.Select2(db.Book.Id, optRating).
			From(db.Book).
			LeftJoin(db.Review).On(db.Review.BookId.EQField(db.Book.Id)).
			Where(db.Book.Id.EQ(bookPractice)).
			Using(d).
			FetchSingle(ctx, q)
		noError(t, "left join nullable rating", err)
		equal(t, "unmatched left join rating valid", joined.V2.Valid, false)
	}

	t.Run("postgres", func(t *testing.T) {
		ctx, tx := library(t)
		run(t, ctx, tx, gooq.Postgres())
	})
	t.Run("sqlite", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)
		run(t, ctx, conn, gooq.SQLite())
	})
}

func TestMR04_AggregatesWindowsAndFrames(t *testing.T) {
	run := func(t *testing.T, ctx context.Context, q gooq.Querier, d gooq.Dialect) {
		// AggregateField.FilterWhere + StringAgg with OrderBy.
		aggRow, err := gooq.Select3(
			gooq.CountStar(),
			gooq.Count(db.Book.Id).FilterWhere(db.Book.Price.GE(35.0)),
			gooq.StringAgg(db.Book.Title, " | ").OrderBy(db.Book.Title.Asc()),
		).
			From(db.Book).
			Using(d).
			FetchSingle(ctx, q)
		noError(t, "filtered count and string_agg", err)
		equal(t, "total books", aggRow.V1, int64(3))
		equal(t, "books >= 35", aggRow.V2, int64(2))
		wantTitles := "The C Programming Language | The Go Programming Language | The Practice of Programming"
		equal(t, "string_agg ordered", aggRow.V3, wantTitles)

		// Named WINDOW + typed RowsBetween frame + extra window functions.
		byPrice := gooq.NewWindow().
			OrderBy(db.Book.Price.Asc()).
			RowsBetween(gooq.UnboundedPreceding(), gooq.CurrentRow())

		winRows, err := gooq.Select6(
			db.Book.Id,
			gooq.RowNumber().OverName("w").As("rn"),
			gooq.Sum(db.Book.Price).OverName("w").As("running_total"),
			gooq.LagWith(db.Book.Price, 1, 0.0).Over().OrderBy(db.Book.Price.Asc()).End().As("prev_price"),
			gooq.Ntile(2).Over().OrderBy(db.Book.Price.Asc()).End().As("bucket"),
			gooq.NthValue(db.Book.Title, 1).OverWindow(byPrice).As("cheapest"),
		).
			From(db.Book).
			Window("w", byPrice).
			OrderBy(db.Book.Price.Asc()).
			Using(d).
			Fetch(ctx, q)
		noError(t, "named window and extra functions", err)
		equal(t, "window row count", len(winRows), 3)
		equal(t, "first rn", winRows[0].V2, int64(1))
		equal(t, "first prev_price default", winRows[0].V4, 0.0)
		equal(t, "second prev_price", winRows[1].V4, 29.50)
		equal(t, "running total at row 2", math.Round(winRows[2].V3*100)/100, 114.49)
		equal(t, "cheapest nth_value", winRows[2].V6, "The Practice of Programming")

		// PercentRank and CumeDist.
		distRows, err := gooq.Select2(
			gooq.PercentRank().Over().OrderBy(db.Book.Price.Asc()).End(),
			gooq.CumeDist().Over().OrderBy(db.Book.Price.Asc()).End(),
		).
			From(db.Book).
			OrderBy(db.Book.Price.Asc()).
			Using(d).
			Fetch(ctx, q)
		noError(t, "percent_rank and cume_dist", err)
		equal(t, "dist rows", len(distRows), 3)
		equal(t, "first percent_rank", distRows[0].V1, 0.0)
		equal(t, "last percent_rank", distRows[2].V1, 1.0)
		equal(t, "last cume_dist", distRows[2].V2, 1.0)

		// WithinGroup: native on PostgreSQL, ErrWithinGroupUnsupported on SQLite.
		medianQ := gooq.Select1(
			gooq.WithinGroup[float64]("PERCENTILE_CONT", []gooq.AnyField{gooq.Val(0.5)}, db.Book.Price.Asc()),
		).From(db.Book).Using(d)
		if d.Name() == "sqlite" {
			_, err := medianQ.FetchSingle(ctx, q)
			if !errors.Is(err, gooq.ErrWithinGroupUnsupported) {
				t.Fatalf("SQLite WithinGroup expected ErrWithinGroupUnsupported, got %v", err)
			}
		} else {
			med, err := medianQ.FetchSingle(ctx, q)
			noError(t, "PG PERCENTILE_CONT", err)
			equal(t, "median price", med.V1, 39.99)
		}
	}

	t.Run("postgres", func(t *testing.T) {
		ctx, tx := library(t)
		run(t, ctx, tx, gooq.Postgres())
	})
	t.Run("sqlite", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)
		run(t, ctx, conn, gooq.SQLite())
	})
}

func TestMR04_ConvertedFieldOnPostgresAndSQLite(t *testing.T) {
	run := func(t *testing.T, ctx context.Context, q gooq.Querier, d gooq.Dialect) {
		priceCents := gooq.ConvertedField(db.Book.Price, centsConverter)

		row, err := gooq.Select2(db.Book.Id, priceCents.As("price_cents")).
			From(db.Book).
			Where(priceCents.EQ(cents(3999))).
			Using(d).
			FetchSingle(ctx, q)
		noError(t, "ConvertedField select", err)
		equal(t, "book id", row.V1, bookGo)
		equal(t, "price cents", row.V2, cents(3999))

		// Update + Returning1 with ConvertedField.
		ret, err := gooq.Update(db.Book).
			Set(priceCents.Set(cents(4250))).
			Where(db.Book.Id.EQ(bookGo)).
			Returning1(priceCents).
			Using(d).
			FetchSingle(ctx, q)
		noError(t, "ConvertedField update returning", err)
		equal(t, "updated cents", ret.V1, cents(4250))

		// Dynamic Select + Record.Field with ConvertedField.
		dyn, err := gooq.Select(priceCents).
			From(db.Book).
			Where(db.Book.Id.EQ(bookGo)).
			Using(d).
			FetchSingle(ctx, q)
		noError(t, "ConvertedField dynamic select", err)
		gotCents, err := dyn.Field(priceCents)
		noError(t, "Record.Field(priceCents)", err)
		equal(t, "dynamic cents", gotCents, cents(4250))

		// FetchInto with ConvertedField.
		type bookPrice struct {
			Price cents `db:"price"`
		}
		bp, err := gooq.Select1(priceCents.As("price")).
			From(db.Book).
			Where(db.Book.Id.EQ(bookGo)).
			Using(d).
			FetchSingleInto[bookPrice](ctx, q)
		noError(t, "FetchSingleInto ConvertedField", err)
		equal(t, "FetchSingleInto cents", bp.Price, cents(4250))

		// Typed Insert.ColumnsN with ConvertedField runs Converter.To.
		newBookID := "b0000000-0000-0000-0000-000000000099"
		_, err = gooq.InsertInto(db.Book).
			Columns8(db.Book.Id, db.Book.AuthorId, db.Book.Title, priceCents, db.Book.PageCount, db.Book.InPrint, db.Book.Attributes, db.Book.CreatedAt).
			Values(newBookID, authorDonovan, "Converted Price Book", cents(1995), int64(120), true, json.RawMessage(`{}`), publishedGo).
			Using(d).
			Execute(ctx, q)
		noError(t, "Insert Columns8 with ConvertedField", err)
		rawPrice, err := gooq.Select1(db.Book.Price).
			From(db.Book).
			Where(db.Book.Id.EQ(newBookID)).
			Using(d).
			FetchSingle(ctx, q)
		noError(t, "select raw inserted dollar price", err)
		equal(t, "stored dollar price", rawPrice.V1, 19.95)
	}

	t.Run("postgres", func(t *testing.T) {
		ctx, tx := library(t)
		run(t, ctx, tx, gooq.Postgres())
	})
	t.Run("sqlite", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)
		run(t, ctx, conn, gooq.SQLite())
	})
}

func TestMR04_PostgresJSONBAndArrays(t *testing.T) {
	t.Run("postgres JSONB operators", func(t *testing.T) {
		ctx, tx := library(t)

		rows, err := gooq.Select1(db.Book.Id).
			From(db.Book).
			Where(db.Book.Attributes.Contains(json.RawMessage(`{"format":"paperback"}`))).
			And(db.Book.Attributes.HasKey("languages")).
			And(db.Book.Attributes.HasAnyKey("languages", "missing")).
			And(db.Book.Attributes.HasAllKeys("format", "languages")).
			OrderBy(db.Book.Id.Asc()).
			Fetch(ctx, tx)
		noError(t, "JSONB predicates", err)
		equal(t, "paperback with languages count", len(rows), 2)

		// ExtractPathText, ConcatJSON, DeleteKey.
		row, err := gooq.Select3(
			db.Book.Attributes.ExtractPathText("languages", "1"),
			db.Book.Attributes.ConcatJSON(json.RawMessage(`{"featured":true}`)).GetAttributeAsText("featured"),
			db.Book.Attributes.DeleteKey("format").HasKey("format"),
		).
			From(db.Book).
			Where(db.Book.Id.EQ(bookGo)).
			FetchSingle(ctx, tx)
		noError(t, "JSONB transform expressions", err)
		equal(t, "extract path text", row.V1, "es")
		equal(t, "concat featured", row.V2, "true")
		equal(t, "deleted key exists", row.V3, false)
	})

	t.Run("sqlite rejects PostgreSQL JSONB operators", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)
		_, err := gooq.Select1(db.Book.Id).
			From(db.Book).
			Where(db.Book.Attributes.HasKey("format")).
			Using(gooq.SQLite()).
			Fetch(ctx, conn)
		if !errors.Is(err, gooq.ErrJSONBOpUnsupported) {
			t.Fatalf("expected ErrJSONBOpUnsupported on SQLite, got %v", err)
		}
	})

	t.Run("postgres ArrayField and ArrayAgg", func(t *testing.T) {
		ctx, tx := library(t)
		_, err := tx.ExecContext(ctx, `CREATE TEMP TABLE mr04_arr (id INT PRIMARY KEY, tags TEXT[], scores BIGINT[]) ON COMMIT DROP`)
		noError(t, "create temp array table", err)

		tbl := gooq.NewTable("mr04_arr")
		id := gooq.NewNumericField[int64](tbl, "id")
		tags := gooq.NewArrayField[string](tbl, "tags")
		scores := gooq.NewArrayField[int64](tbl, "scores")

		_, err = gooq.InsertInto(tbl).
			Set(id.Set(1)).
			Set(tags.Set([]string{"go", "sql,typed", `quote"test`})).
			Set(scores.Set([]int64{10, 20, 30})).
			Execute(ctx, tx)
		noError(t, "insert array row 1", err)

		_, err = gooq.InsertInto(tbl).
			Set(id.Set(2)).
			Set(tags.Set([]string{"rust", "go"})).
			Set(scores.Set([]int64{20, 20})).
			Execute(ctx, tx)
		noError(t, "insert array row 2", err)

		got, err := gooq.Select4(id, tags, scores, tags.Cardinality()).
			From(tbl).
			Where(tags.ArrayContains("go", "sql,typed")).
			And(tags.ArrayOverlaps("sql,typed", "python")).
			And(tags.Any("go")).
			And(scores.ArrayLength().EQ(3)).
			FetchSingle(ctx, tx)
		noError(t, "query ArrayField predicates and scan", err)
		equal(t, "row id", got.V1, int64(1))
		if !reflect.DeepEqual(got.V2, []string{"go", "sql,typed", `quote"test`}) {
			t.Fatalf("scanned tags = %#v", got.V2)
		}
		if !reflect.DeepEqual(got.V3, []int64{10, 20, 30}) {
			t.Fatalf("scanned scores = %#v", got.V3)
		}
		equal(t, "cardinality", got.V4, int64(3))

		// All() matches row 2 where every score is 20.
		allRow, err := gooq.Select1(id).From(tbl).Where(scores.All(20)).FetchSingle(ctx, tx)
		noError(t, "scores.All(20)", err)
		equal(t, "all matched id", allRow.V1, int64(2))

		// ArrayAgg across books.
		aggTitles, err := gooq.Select1(gooq.ArrayAgg(db.Book.Title)).
			From(db.Book).
			FetchSingle(ctx, tx)
		noError(t, "ArrayAgg titles", err)
		equal(t, "ArrayAgg length", len(aggTitles.V1), 3)

		// Array[uint8] scans as SMALLINT[] -> []uint8.
		u8, err := gooq.Select1(gooq.Array(uint8(1), uint8(2), uint8(255))).FetchSingle(ctx, tx)
		noError(t, "Array[uint8] scan", err)
		if !reflect.DeepEqual(u8.V1, []uint8{1, 2, 255}) {
			t.Fatalf("Array[uint8] = %#v", u8.V1)
		}

		// Custom enum array column with NewArrayFieldOf.
		_, err = tx.ExecContext(ctx, `CREATE TEMP TABLE mr04_enum_arr (id INT PRIMARY KEY, states book_status[]) ON COMMIT DROP`)
		noError(t, "create temp enum array table", err)
		enumTbl := gooq.NewTable("mr04_enum_arr")
		enumID := gooq.NewNumericField[int64](enumTbl, "id")
		states := gooq.NewArrayFieldOf[db.BookStatus](enumTbl, "states", "book_status")
		_, err = gooq.InsertInto(enumTbl).
			Columns2(enumID, states).
			Values(1, []db.BookStatus{db.BookStatusDraft, db.BookStatusInPrint}).
			Execute(ctx, tx)
		noError(t, "insert custom enum array", err)
		enumRow, err := gooq.Select1(states).
			From(enumTbl).
			Where(states.ArrayContains(db.BookStatusDraft)).
			FetchSingle(ctx, tx)
		noError(t, "select custom enum array", err)
		if !reflect.DeepEqual(enumRow.V1, []db.BookStatus{db.BookStatusDraft, db.BookStatusInPrint}) {
			t.Fatalf("custom enum array = %#v", enumRow.V1)
		}
	})

	t.Run("postgres Inline string safety under standard_conforming_strings=off", func(t *testing.T) {
		ctx, tx := library(t)
		_, err := tx.ExecContext(ctx, `SET LOCAL standard_conforming_strings = off`)
		noError(t, "disable standard_conforming_strings", err)
		raw := `a\nb\'c\\d`
		got, err := gooq.Select1(gooq.Inline(raw)).FetchSingle(ctx, tx)
		noError(t, "inline string with standard_conforming_strings=off", err)
		equal(t, "round-tripped literal", got.V1, raw)
	})

	t.Run("sqlite rejects PostgreSQL ArrayField", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)
		_, err := gooq.Select1(gooq.ArrayAgg(db.Book.Title)).
			From(db.Book).
			Using(gooq.SQLite()).
			Fetch(ctx, conn)
		if !errors.Is(err, gooq.ErrArrayUnsupported) {
			t.Fatalf("expected ErrArrayUnsupported on SQLite, got %v", err)
		}
	})
}
