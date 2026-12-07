package integration

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cgardev/gooq"
	"github.com/cgardev/gooq/integration/internal/db"
)

func TestMR05_CTEsAndDerivedTables(t *testing.T) {
	run := func(t *testing.T, ctx context.Context, conn gooq.Querier, d gooq.Dialect) {
		qdb := gooq.New(conn, d)

		// Regular + Materialized + NotMaterialized CTEs + DerivedTable (AsTable).
		expensive := gooq.NameCTE("expensive").AsMaterialized(
			gooq.Select3(db.Book.Id, db.Book.AuthorId, db.Book.Price).
				From(db.Book).
				Where(db.Book.Price.GE(35.0)),
		)
		summary := gooq.NameCTE("author_totals").AsNotMaterialized(
			gooq.Select2(
				expensive.Field(db.Book.AuthorId),
				gooq.Count(expensive.Field(db.Book.Id)).As("cnt"),
			).From(expensive).GroupBy(expensive.Field(db.Book.AuthorId)),
		)

		rows, err := gooq.With(expensive).With(summary).
			Select2(db.Author.Name, summary.Column[int64]("cnt")).
			From(db.Author).
			InnerJoin(summary).On(db.Author.Id.EQField(summary.Field(db.Book.AuthorId))).
			OrderBy(db.Author.Name.Asc()).
			Fetch(ctx, qdb)
		noError(t, "chained materialized/not-materialized CTE", err)
		equal(t, "author count", len(rows), 2)
		equal(t, "first author", rows[0].V1, "Alan Donovan")
		equal(t, "first count", rows[0].V2, int64(1))
		equal(t, "second author", rows[1].V1, "Brian Kernighan")
		equal(t, "second count", rows[1].V2, int64(1))

		// Recursive CTE: generate integers 1..5.
		numsDef := gooq.NameCTE("nums").Columns("n")
		nCol := gooq.NewNumericField[int64](gooq.NewTable("nums"), "n")
		seedQ := gooq.Select1(gooq.CastType(gooq.Val(int64(1)), gooq.SQLInt8).As("n"))
		stepQ := gooq.Select1(nCol.Add(1)).
			From(numsDef).
			Where(nCol.LT(5))
		nums := numsDef.As(seedQ.UnionAll(stepQ))

		recRows, err := gooq.WithRecursive(nums).
			Select1(nums.Column[int64]("n")).
			From(nums).
			OrderBy(nums.Column[int64]("n").Asc()).
			Fetch(ctx, qdb)
		noError(t, "recursive CTE", err)
		var gotNums []int64
		for _, r := range recRows {
			gotNums = append(gotNums, r.V1)
		}
		if !reflect.DeepEqual(gotNums, []int64{1, 2, 3, 4, 5}) {
			t.Fatalf("recursive nums = %v, want [1 2 3 4 5]", gotNums)
		}

		// DerivedTable (AsTable) joined with db.Author.
		perAuthor := gooq.Select2(
			db.Book.AuthorId,
			gooq.Avg(db.Book.Price).As("avg_price"),
		).From(db.Book).GroupBy(db.Book.AuthorId).AsTable("stats")

		derivedRows, err := gooq.Select2(db.Author.Name, perAuthor.Column[float64]("avg_price")).
			From(db.Author).
			InnerJoin(perAuthor).On(db.Author.Id.EQField(perAuthor.Field(db.Book.AuthorId))).
			OrderBy(db.Author.Name.Asc()).
			Fetch(ctx, qdb)
		noError(t, "derived table join", err)
		equal(t, "derived count", len(derivedRows), 2)
		equal(t, "Donovan avg", derivedRows[0].V2, 39.99)
		equal(t, "Kernighan avg", derivedRows[1].V2, 37.25)

		// DML with CTE: delete reviews belonging to a CTE of low-rating reviews.
		lowRevs := gooq.AsCTE("low_revs",
			gooq.Select1(db.Review.Id).From(db.Review).Where(db.Review.Rating.LE(3)),
		)
		deleted, err := gooq.With(lowRevs).
			DeleteFrom(db.Review).
			Where(db.Review.Id.InTypedSubquery(gooq.Select1(lowRevs.Field(db.Review.Id)).From(lowRevs))).
			Returning1(db.Review.Id).
			Fetch(ctx, qdb)
		noError(t, "CTE delete", err)
		equal(t, "deleted low reviews", len(deleted), 1)
		equal(t, "deleted review id", deleted[0].V1, reviewCAnonymous)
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

func TestMR05_JoinsAndDistinctOn(t *testing.T) {
	runCommon := func(t *testing.T, ctx context.Context, conn gooq.Querier, d gooq.Dialect) {
		qdb := gooq.New(conn, d)

		// Insert an author with zero books so FullJoin / LeftAntiJoin / LeftSemiJoin distinguish rows.
		const authorEmpty = "a0000000-0000-0000-0000-000000000099"
		_, err := gooq.InsertInto(db.Author).
			Columns4(db.Author.Id, db.Author.Name, db.Author.Email, db.Author.CreatedAt).
			Values(authorEmpty, "Empty Author", "empty@example.com", time.Now().UTC()).
			Execute(ctx, qdb)
		noError(t, "insert empty author", err)

		// OnKey using generated ForeignKeyMeta (book.author_id -> author.id).
		var authorFK gooq.ForeignKeyMeta
		for _, fk := range db.Book.ForeignKeys() {
			if len(fk.Columns) == 1 && fk.Columns[0] == "author_id" {
				authorFK = fk
				break
			}
		}
		if len(authorFK.Columns) == 0 {
			t.Fatal("expected author_id foreign key on db.Book")
		}
		fkRows, err := gooq.Select2(db.Book.Title, db.Author.Name).
			From(db.Book).
			InnerJoin(db.Author).OnKey(authorFK).
			OrderBy(db.Book.Title.Asc()).
			Fetch(ctx, qdb)
		noError(t, "OnKey join", err)
		equal(t, "OnKey row count", len(fkRows), 3)

		// FullJoin keeps the bookless author.
		fullRows, err := gooq.Select2(db.Author.Name, gooq.Nullable(db.Book.Title)).
			From(db.Author).
			FullJoin(db.Book).On(db.Book.AuthorId.EQField(db.Author.Id)).
			OrderBy(db.Author.Name.Asc(), db.Book.Title.Asc().NullsLast()).
			Fetch(ctx, qdb)
		noError(t, "FullJoin", err)
		equal(t, "FullJoin row count", len(fullRows), 4)
		equal(t, "bookless author name", fullRows[3].V1, "Empty Author")
		equal(t, "bookless author has NULL title", fullRows[3].V2.Valid, false)

		// LeftSemiJoin (authors WITH books) and LeftAntiJoin (authors WITHOUT books).
		semiRows, err := gooq.Select1(db.Author.Id).
			From(db.Author).
			LeftSemiJoin(db.Book).On(db.Book.AuthorId.EQField(db.Author.Id)).
			OrderBy(db.Author.Id.Asc()).
			Fetch(ctx, qdb)
		noError(t, "LeftSemiJoin", err)
		equal(t, "semi count", len(semiRows), 2)

		antiRows, err := gooq.Select1(db.Author.Id).
			From(db.Author).
			LeftAntiJoin(db.Book).On(db.Book.AuthorId.EQField(db.Author.Id)).
			Fetch(ctx, qdb)
		noError(t, "LeftAntiJoin", err)
		equal(t, "anti count", len(antiRows), 1)
		equal(t, "anti author id", antiRows[0].V1, authorEmpty)

		// CrossJoin (3 authors * 3 books = 9 pairs).
		crossCnt, err := gooq.Select1(gooq.Count(gooq.Star())).
			From(db.Author).
			CrossJoin(db.Book).
			FetchSingle(ctx, qdb)
		noError(t, "CrossJoin", err)
		equal(t, "cross product count", crossCnt.V1, int64(9))

		// Using(col) with self-join on book.id.
		b2 := db.Book.As("b2")
		usingRows, err := gooq.Select1(db.Book.Id).
			From(db.Book).
			InnerJoin(b2).Using(db.Book.Id).
			OrderBy(db.Book.Id.Asc()).
			Fetch(ctx, qdb)
		noError(t, "Join Using", err)
		equal(t, "Using count", len(usingRows), 3)
	}

	t.Run("postgres", func(t *testing.T) {
		ctx, tx := library(t)
		runCommon(t, ctx, tx, gooq.Postgres())
		qdb := gooq.New(tx, gooq.Postgres())

		// PostgreSQL LATERAL join: top-priced book per author.
		topBook := gooq.Select2(db.Book.Title, db.Book.Price).
			From(db.Book).
			Where(db.Book.AuthorId.EQField(db.Author.Id)).
			OrderBy(db.Book.Price.Desc()).
			Limit(1).
			AsTable("top_book")

		latRows, err := gooq.Select3(
			db.Author.Name,
			topBook.Field(db.Book.Title),
			topBook.Field(db.Book.Price),
		).
			From(db.Author).
			InnerJoinLateral(topBook).On(gooq.True()).
			OrderBy(db.Author.Name.Asc()).
			Fetch(ctx, qdb)
		noError(t, "PG Lateral join", err)
		equal(t, "lateral rows", len(latRows), 2)
		equal(t, "Kernighan top book", latRows[1].V2, "The C Programming Language")

		// PostgreSQL DISTINCT ON: highest-priced book per author.
		distRows, err := gooq.Select2(db.Book.AuthorId, db.Book.Title).
			DistinctOn(db.Book.AuthorId).
			From(db.Book).
			OrderBy(db.Book.AuthorId.Asc(), db.Book.Price.Desc()).
			Fetch(ctx, qdb)
		noError(t, "PG DistinctOn", err)
		equal(t, "distinct on count", len(distRows), 2)
		equal(t, "Kernighan distinct on", distRows[1].V2, "The C Programming Language")
	})

	t.Run("sqlite", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)
		runCommon(t, ctx, conn, gooq.SQLite())
		qdb := gooq.New(conn, gooq.SQLite())

		topBook := gooq.Select1(db.Book.Title).From(db.Book).Limit(1).AsTable("tb")
		if _, err := gooq.Select1(db.Author.Name).
			From(db.Author).
			InnerJoinLateral(topBook).On(gooq.True()).
			Fetch(ctx, qdb); !errors.Is(err, gooq.ErrLateralUnsupported) {
			t.Fatalf("SQLite Lateral: got %v, want ErrLateralUnsupported", err)
		}
		if _, err := gooq.Select1(db.Book.Title).
			DistinctOn(db.Book.AuthorId).
			From(db.Book).
			Fetch(ctx, qdb); !errors.Is(err, gooq.ErrDistinctOnUnsupported) {
			t.Fatalf("SQLite DistinctOn: got %v, want ErrDistinctOnUnsupported", err)
		}
	})
}

func TestMR05_RowTuplesSeekAndPagination(t *testing.T) {
	run := func(t *testing.T, ctx context.Context, conn gooq.Querier, d gooq.Dialect) {
		qdb := gooq.New(conn, d)

		// Row2 comparison + In.
		r2 := gooq.Row2(db.Book.Price, db.Book.Id)
		gtRows, err := gooq.Select1(db.Book.Id).
			From(db.Book).
			Where(r2.GT(29.50, bookPractice)).
			OrderBy(db.Book.Price.Asc()).
			Fetch(ctx, qdb)
		noError(t, "Row2 GT", err)
		equal(t, "Row2 GT count", len(gtRows), 2)
		equal(t, "first after Practice", gtRows[0].V1, bookGo)
		equal(t, "second after Practice", gtRows[1].V1, bookC)

		// Uniform ASC keyset pagination with OrderBy2 + Seek + LimitParam.
		page1, err := gooq.Select2(db.Book.Price, db.Book.Id).
			From(db.Book).
			OrderBy2(gooq.Asc(db.Book.Price), gooq.Asc(db.Book.Id)).
			LimitParam(2).
			Fetch(ctx, qdb)
		noError(t, "seek page 1", err)
		equal(t, "page 1 len", len(page1), 2)
		equal(t, "page 1[0]", page1[0].V2, bookPractice)
		equal(t, "page 1[1]", page1[1].V2, bookGo)

		last := page1[len(page1)-1]
		page2, err := gooq.Select2(db.Book.Price, db.Book.Id).
			From(db.Book).
			OrderBy2(gooq.Asc(db.Book.Price), gooq.Asc(db.Book.Id)).
			Seek(last.V1, last.V2).
			LimitParam(2).
			Fetch(ctx, qdb)
		noError(t, "seek page 2", err)
		equal(t, "page 2 len", len(page2), 1)
		equal(t, "page 2[0]", page2[0].V2, bookC)

		// SeekBefore walks backward from bookC -> returns bookPractice & bookGo.
		prev, err := gooq.Select2(db.Book.Price, db.Book.Id).
			From(db.Book).
			OrderBy2(gooq.Asc(db.Book.Price), gooq.Asc(db.Book.Id)).
			SeekBefore(page2[0].V1, page2[0].V2).
			Fetch(ctx, qdb)
		noError(t, "SeekBefore", err)
		equal(t, "prev len", len(prev), 2)

		// Mixed-direction keyset pagination: Price DESC, Id ASC.
		mix1, err := gooq.Select2(db.Book.Price, db.Book.Id).
			From(db.Book).
			OrderBy2(gooq.Desc(db.Book.Price), gooq.Asc(db.Book.Id)).
			LimitParam(1).
			Fetch(ctx, qdb)
		noError(t, "mixed page 1", err)
		equal(t, "mixed[0]", mix1[0].V2, bookC)

		mix2, err := gooq.Select2(db.Book.Price, db.Book.Id).
			From(db.Book).
			OrderBy2(gooq.Desc(db.Book.Price), gooq.Asc(db.Book.Id)).
			Seek(mix1[0].V1, mix1[0].V2).
			LimitParam(1).
			OffsetParam(0).
			Fetch(ctx, qdb)
		noError(t, "mixed page 2", err)
		equal(t, "mixed[1]", mix2[0].V2, bookGo)
	}

	t.Run("postgres", func(t *testing.T) {
		ctx, tx := library(t)
		run(t, ctx, tx, gooq.Postgres())
		qdb := gooq.New(tx, gooq.Postgres())

		// Insert a 4th book tied at price 45.00 to exercise FETCH FIRST 1 ROWS WITH TIES.
		const bookTied = "b0000000-0000-0000-0000-000000000004"
		_, err := gooq.InsertInto(db.Book).
			Columns(db.Book.Id, db.Book.AuthorId, db.Book.Title, db.Book.Price, db.Book.PageCount, db.Book.InPrint, db.Book.Attributes).
			Values(bookTied, authorDonovan, "Tied Price Book", 45.00, int64(200), true, doc(t, map[string]any{})).
			Execute(ctx, qdb)
		noError(t, "insert tied book", err)

		tiedRows, err := gooq.Select2(db.Book.Id, db.Book.Price).
			From(db.Book).
			OrderBy(db.Book.Price.Desc()).
			Limit(1).
			WithTies().
			Fetch(ctx, qdb)
		noError(t, "PG WithTies", err)
		equal(t, "tied count", len(tiedRows), 2)
	})

	t.Run("sqlite", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)
		run(t, ctx, conn, gooq.SQLite())
		qdb := gooq.New(conn, gooq.SQLite())

		if _, err := gooq.Select1(db.Book.Id).
			From(db.Book).
			OrderBy(db.Book.Price.Desc()).
			Limit(1).
			WithTies().
			Fetch(ctx, qdb); !errors.Is(err, gooq.ErrWithTiesUnsupported) {
			t.Fatalf("SQLite WithTies: got %v, want ErrWithTiesUnsupported", err)
		}
	})
}

func TestMR05_TruncateExplainAndMerge(t *testing.T) {
	t.Run("postgres", func(t *testing.T) {
		ctx, tx := library(t)
		qdb := gooq.New(tx, gooq.Postgres())

		// EXPLAIN & EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) -> valid JSON plan.
		targetQ := gooq.Select1(db.Book.Title).From(db.Book).Where(db.Book.Price.GT(30.0))
		planLines, err := gooq.Explain(targetQ).FetchPlan(ctx, qdb)
		noError(t, "PG Explain", err)
		if len(planLines) == 0 {
			t.Fatal("expected non-empty PG EXPLAIN plan")
		}

		jsonLines, err := gooq.ExplainAnalyze(targetQ).Buffers().Format(gooq.ExplainJSON).FetchPlan(ctx, qdb)
		noError(t, "PG Explain JSON", err)
		var parsed any
		if err := json.Unmarshal([]byte(strings.Join(jsonLines, "\n")), &parsed); err != nil {
			t.Fatalf("expected valid JSON plan, got %v (%q)", err, strings.Join(jsonLines, "\n"))
		}

		// TRUNCATE TABLE "review" removes all 4 seeded reviews.
		_, err = gooq.Truncate(db.Review).Execute(ctx, qdb)
		noError(t, "PG Truncate review", err)
		cnt, err := gooq.Select1(gooq.Count(gooq.Star())).From(db.Review).FetchSingle(ctx, qdb)
		noError(t, "count reviews after truncate", err)
		equal(t, "reviews after truncate", cnt.V1, int64(0))

		// PostgreSQL 17/18 MERGE INTO with WHEN MATCHED, WHEN NOT MATCHED,
		// WHEN NOT MATCHED BY SOURCE, and RETURNING merge_action(), id, title.
		const bookNew = "b0000000-0000-0000-0000-000000000099"
		row1 := gooq.Select4(
			gooq.ExprOf(gooq.Val(bookGo)).CastType(gooq.SQLUUID).AsExpr("id"),
			gooq.Val("The Go Programming Language (2nd Ed)").As("title"),
			gooq.ExprOf(gooq.Val(42.50)).CastType(gooq.SQLFloat8).AsExpr("price"),
			gooq.ExprOf(gooq.Val(authorDonovan)).CastType(gooq.SQLUUID).AsExpr("author_id"),
		)
		row2 := gooq.Select4(
			gooq.ExprOf(gooq.Val(bookNew)).CastType(gooq.SQLUUID).AsExpr("id"),
			gooq.Val("Concurrency in Go").As("title"),
			gooq.ExprOf(gooq.Val(35.00)).CastType(gooq.SQLFloat8).AsExpr("price"),
			gooq.ExprOf(gooq.Val(authorDonovan)).CastType(gooq.SQLUUID).AsExpr("author_id"),
		)
		incoming := gooq.AsCTE("incoming", row1.UnionAll(row2))
		incID := incoming.Column[string]("id")
		incTitle := incoming.Column[string]("title")
		incPrice := incoming.Column[float64]("price")
		incAuthor := incoming.Column[string]("author_id")

		mergeRows, err := gooq.With(incoming).
			MergeInto(db.Book).
			UsingTable(incoming).
			On(db.Book.Id.EQField(incID)).
			WhenMatchedThenUpdate(
				db.Book.Title.SetField(incTitle),
				db.Book.Price.SetField(incPrice),
			).
			WhenNotMatchedThenInsert(
				db.Book.Id.SetField(incID),
				db.Book.AuthorId.SetField(incAuthor),
				db.Book.Title.SetField(incTitle),
				db.Book.Price.SetField(incPrice),
				db.Book.PageCount.Set(int64(250)),
				db.Book.InPrint.Set(true),
				db.Book.Attributes.Set(doc(t, map[string]any{"source": "merge"})),
			).
			WhenNotMatchedBySourceAndThenDelete(db.Book.Id.EQ(bookPractice)).
			Returning3(gooq.MergeAction(), db.Book.Id, db.Book.Title).
			Fetch(ctx, qdb)
		noError(t, "PG 17+ MERGE RETURNING", err)

		actions := make(map[string]string, len(mergeRows))
		for _, r := range mergeRows {
			actions[r.V2] = r.V1
		}
		equal(t, "MERGE returned row count", len(mergeRows), 3)
		equal(t, "bookGo action", actions[bookGo], "UPDATE")
		equal(t, "bookNew action", actions[bookNew], "INSERT")
		equal(t, "bookPractice action", actions[bookPractice], "DELETE")
	})

	t.Run("sqlite", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)
		qdb := gooq.New(conn, gooq.SQLite())

		// SQLite EXPLAIN QUERY PLAN extracts detail lines.
		targetQ := gooq.Select1(db.Book.Title).From(db.Book).Where(db.Book.Price.GT(30.0))
		planLines, err := gooq.Explain(targetQ).FetchPlan(ctx, qdb)
		noError(t, "SQLite Explain", err)
		if len(planLines) == 0 || !strings.Contains(strings.ToUpper(planLines[0]), "BOOK") {
			t.Fatalf("unexpected SQLite plan: %v", planLines)
		}
		if _, err := gooq.ExplainAnalyze(targetQ).FetchPlan(ctx, qdb); !errors.Is(err, gooq.ErrExplainOptionUnsupported) {
			t.Fatalf("SQLite ExplainAnalyze: got %v, want ErrExplainOptionUnsupported", err)
		}

		// SQLite Truncate executes DELETE FROM "review".
		_, err = gooq.Truncate(db.Review).Execute(ctx, qdb)
		noError(t, "SQLite Truncate review", err)
		cnt, err := gooq.Select1(gooq.Count(gooq.Star())).From(db.Review).FetchSingle(ctx, qdb)
		noError(t, "count reviews after sqlite truncate", err)
		equal(t, "sqlite reviews after truncate", cnt.V1, int64(0))

		if _, err := gooq.Truncate(db.Review).Cascade().Execute(ctx, qdb); !errors.Is(err, gooq.ErrTruncateOptionUnsupported) {
			t.Fatalf("SQLite Truncate Cascade: got %v, want ErrTruncateOptionUnsupported", err)
		}

		// SQLite MERGE returns ErrMergeUnsupported.
		if _, err := gooq.MergeInto(db.Book).
			UsingTable(db.Book.As("s")).
			On(db.Book.Id.EQField(db.Book.As("s").Id)).
			WhenMatchedThenDelete().
			Execute(ctx, qdb); !errors.Is(err, gooq.ErrMergeUnsupported) {
			t.Fatalf("SQLite MERGE: got %v, want ErrMergeUnsupported", err)
		}
	})
}

func TestMR05_ReviewRegressionsLive(t *testing.T) {
	runBoth := func(t *testing.T, ctx context.Context, conn gooq.Querier, d gooq.Dialect) {
		qdb := gooq.New(conn, d)

		// 1. Leading With hoisted across UnionAll executes cleanly on both PG and SQLite.
		c := gooq.AsCTE("c", gooq.Select1(db.Book.Id).From(db.Book).Where(db.Book.Id.EQ(bookGo)))
		unionRows, err := gooq.With(c).
			Select1(c.Field(db.Book.Id)).From(c).
			UnionAll(gooq.Select1(c.Field(db.Book.Id)).From(c)).
			Fetch(ctx, qdb)
		noError(t, "With UnionAll", err)
		equal(t, "With UnionAll count", len(unionRows), 2)

		// 2. GroupBy + aggregate Seek executes via HAVING on both PG and SQLite.
		cnt := gooq.Count(gooq.Star())
		grpRows, err := gooq.Select2(db.Book.AuthorId, cnt).
			From(db.Book).
			GroupBy(db.Book.AuthorId).
			OrderBy1(gooq.Asc(cnt)).
			Seek(1).
			Fetch(ctx, qdb)
		noError(t, "GroupBy aggregate Seek", err)
		equal(t, "authors with >1 book", len(grpRows), 1)
		equal(t, "prolific author", grpRows[0].V1, authorKernighan)

		// 3. Seek across NULL boundary with WithNullsLast does not skip NULL rows.
		// Seeded books: bookGo has subtitle "An Idiomatic Guide"; bookPractice & bookC have NULL subtitle.
		nullBoundaryRows, err := gooq.Select2(db.Book.Id, db.Book.Subtitle).
			From(db.Book).
			OrderBy1(gooq.Asc(db.Book.Subtitle).WithNullsLast()).
			Seek(text("An Idiomatic Guide")).
			Fetch(ctx, qdb)
		noError(t, "Seek across NULL boundary", err)
		equal(t, "NULL subtitle books returned after non-NULL cursor", len(nullBoundaryRows), 2)

		// 4. LeftSemiJoin followed by FullJoin preserves unmatched right-hand rows.
		extra := db.Author.As("extra")
		sjRows, err := gooq.Select2(gooq.Nullable(db.Book.Id), gooq.Nullable(extra.Id)).
			From(db.Book).
			LeftSemiJoin(db.Author).On(db.Author.Id.EQField(db.Book.AuthorId)).
			FullJoin(extra).On(gooq.False()).
			Fetch(ctx, qdb)
		noError(t, "LeftSemiJoin + FullJoin", err)
		// 3 books (with matching authors) + 2 unmatched extra authors = 5 rows.
		equal(t, "LeftSemiJoin + FullJoin row count", len(sjRows), 5)
	}

	t.Run("postgres", func(t *testing.T) {
		ctx, tx := library(t)
		runBoth(t, ctx, tx, gooq.Postgres())
		qdb := gooq.New(tx, gooq.Postgres())

		// 5. DISTINCT ON + Seek on PostgreSQL:
		// DISTINCT ON (author_id) ordered by author_id ASC, price DESC yields:
		//   (authorDonovan, 39.99), (authorKernighan, 45.00).
		// Seeking past (authorDonovan, 39.99) yields only (authorKernighan, 45.00),
		// and seeking past (authorKernighan, 45.00) must yield 0 rows (NOT (authorKernighan, 29.50)).
		p1, err := gooq.Select2(db.Book.AuthorId, db.Book.Price).
			DistinctOn(db.Book.AuthorId).
			From(db.Book).
			OrderBy2(gooq.Asc(db.Book.AuthorId), gooq.Desc(db.Book.Price)).
			Seek(authorDonovan, 39.99).
			Fetch(ctx, qdb)
		noError(t, "DistinctOn Seek page 2", err)
		equal(t, "DistinctOn Seek page 2 len", len(p1), 1)
		equal(t, "DistinctOn Seek page 2 author", p1[0].V1, authorKernighan)
		equal(t, "DistinctOn Seek page 2 price", p1[0].V2, 45.00)

		p2, err := gooq.Select2(db.Book.AuthorId, db.Book.Price).
			DistinctOn(db.Book.AuthorId).
			From(db.Book).
			OrderBy2(gooq.Asc(db.Book.AuthorId), gooq.Desc(db.Book.Price)).
			Seek(authorKernighan, 45.00).
			Fetch(ctx, qdb)
		noError(t, "DistinctOn Seek past last", err)
		equal(t, "DistinctOn Seek must not resurrect lower-priced Kernighan row", len(p2), 0)
	})

	t.Run("sqlite", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)
		runBoth(t, ctx, conn, gooq.SQLite())
	})
}
