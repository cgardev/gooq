package integration

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/cgardev/gooq"
	"github.com/cgardev/gooq/integration/internal/db"
)

func TestMR02FluentGenericsPostgres(t *testing.T) {
	ctx, tx := library(t)
	runMR02CommonSuite(t, ctx, tx, gooq.Postgres())

	t.Run("SetDefault, OnConflictOnConstraint, IntersectAll, ExceptAll", func(t *testing.T) {
		_, err := tx.ExecContext(ctx, `
			CREATE TEMP TABLE mr02_items (
				id BIGSERIAL PRIMARY KEY,
				code TEXT NOT NULL,
				qty INT NOT NULL DEFAULT 7,
				CONSTRAINT mr02_items_code_uq UNIQUE (code)
			)
		`)
		noError(t, "create mr02_items", err)

		tbl := gooq.NewTable("mr02_items")
		idCol := gooq.NewNumericField[int64](tbl, "id")
		codeCol := gooq.NewStringField(tbl, "code")
		qtyCol := gooq.NewNumericField[int32](tbl, "qty")

		inserted, err := gooq.InsertInto(tbl).
			Columns2(codeCol, qtyCol).
			Values("alpha", 10).
			Returning2(idCol, qtyCol).
			FetchSingle(ctx, tx)
		noError(t, "insert mr02_items", err)
		id, qty := inserted.Unpack()
		equal(t, "initial qty", qty, int32(10))

		// SetDefault resets qty back to column default 7.
		resetQty, err := gooq.Update(tbl).
			Set(qtyCol.SetDefault()).
			Where(idCol.EQ(id)).
			Returning1(qtyCol).
			FetchSingle(ctx, tx)
		noError(t, "SetDefault", err)
		equal(t, "default qty", resetQty.Unpack(), int32(7))

		// OnConflictOnConstraint updates qty when code collides.
		upserted, err := gooq.InsertInto(tbl).
			Columns2(codeCol, qtyCol).
			Values("alpha", 99).
			OnConflictOnConstraint("mr02_items_code_uq").
			DoUpdateSet(gooq.SetToExcluded(qtyCol)).
			Returning1(qtyCol).
			FetchSingle(ctx, tx)
		noError(t, "OnConflictOnConstraint", err)
		equal(t, "upserted qty", upserted.Unpack(), int32(99))

		// INTERSECT ALL and EXCEPT ALL preserve duplicate multiplicity.
		_, err = tx.ExecContext(ctx, `
			CREATE TEMP TABLE mr02_a (v INT);
			CREATE TEMP TABLE mr02_b (v INT);
			INSERT INTO mr02_a VALUES (1), (1), (2);
			INSERT INTO mr02_b VALUES (1), (1), (1);
		`)
		noError(t, "seed setop tables", err)
		tA := gooq.NewTable("mr02_a")
		tB := gooq.NewTable("mr02_b")
		vA := gooq.NewNumericField[int32](tA, "v")
		vB := gooq.NewNumericField[int32](tB, "v")

		ia, err := gooq.Select1(vA).From(tA).IntersectAll(gooq.Select1(vB).From(tB)).Fetch(ctx, tx)
		noError(t, "IntersectAll", err)
		equal(t, "IntersectAll len", len(ia), 2)

		ea, err := gooq.Select1(vA).From(tA).ExceptAll(gooq.Select1(vB).From(tB)).Fetch(ctx, tx)
		noError(t, "ExceptAll", err)
		equal(t, "ExceptAll len", len(ea), 1)
		equal(t, "ExceptAll val", ea[0].Unpack(), int32(2))
	})
}

func TestMR02FluentGenericsSQLite(t *testing.T) {
	ctx, conn := sqliteLibrary(t)
	runMR02CommonSuite(t, ctx, conn, gooq.SQLite())
}

func runMR02CommonSuite(t *testing.T, ctx context.Context, conn gooq.Querier, d gooq.Dialect) {
	t.Helper()

	type bookBrief struct {
		ID       string  `db:"id"`
		AuthorID string  `db:"author_id"`
		Title    string  `db:"title"`
		Price    float64 `db:"price"`
	}

	t.Run("fluent FetchInto, FetchMapBy, FetchGroupsBy, FetchAs, FetchSeq, FetchExists, FetchCount", func(t *testing.T) {
		base := gooq.Select4(db.Book.Id, db.Book.AuthorId, db.Book.Title, db.Book.Price).
			From(db.Book).
			OrderBy(db.Book.Id.Asc()).
			Using(d)

		books, err := base.FetchInto[bookBrief](ctx, conn)
		noError(t, "FetchInto", err)
		if len(books) < 3 {
			t.Fatalf("expected at least 3 books, got %d", len(books))
		}

		byID, err := base.FetchMapBy(ctx, conn, func(b bookBrief) string { return b.ID })
		noError(t, "FetchMapBy", err)
		equal(t, "FetchMapBy count", len(byID), len(books))

		byAuthor, err := base.FetchGroupsBy(ctx, conn, func(b bookBrief) string { return b.AuthorID })
		noError(t, "FetchGroupsBy", err)
		if len(byAuthor) == 0 {
			t.Fatal("expected non-empty FetchGroupsBy")
		}

		titles, err := base.FetchAs(ctx, conn, func(r gooq.Record4[string, string, string, float64]) string {
			_, _, title, _ := r.Unpack()
			return title
		})
		noError(t, "FetchAs", err)
		equal(t, "FetchAs len", len(titles), len(books))

		firstAny, ok, err := base.FetchAny(ctx, conn)
		noError(t, "FetchAny", err)
		equal(t, "FetchAny ok", ok, true)
		equal(t, "FetchAny id", firstAny.V1, books[0].ID)

		firstDTO, ok, err := base.FetchAnyInto[bookBrief](ctx, conn)
		noError(t, "FetchAnyInto", err)
		equal(t, "FetchAnyInto ok", ok, true)
		equal(t, "FetchAnyInto id", firstDTO.ID, books[0].ID)

		// FetchSeq with early break
		var streamed []string
		for r, err := range base.FetchSeq(ctx, conn) {
			noError(t, "FetchSeq", err)
			streamed = append(streamed, r.V1)
			if len(streamed) == 2 {
				break
			}
		}
		equal(t, "FetchSeq early break", len(streamed), 2)

		var streamedDTO []bookBrief
		for b, err := range base.FetchSeqInto[bookBrief](ctx, conn) {
			noError(t, "FetchSeqInto", err)
			streamedDTO = append(streamedDTO, b)
			break
		}
		equal(t, "FetchSeqInto early break", len(streamedDTO), 1)

		exists, err := gooq.Select1(db.Book.Id).From(db.Book).Where(db.Book.Id.EQ(bookGo)).Using(d).FetchExists(ctx, conn)
		noError(t, "FetchExists true", err)
		equal(t, "FetchExists true", exists, true)

		missingID := "00000000-0000-0000-0000-000000000000"
		missing, err := gooq.Select1(db.Book.Id).From(db.Book).Where(db.Book.Id.EQ(missingID)).Using(d).FetchExists(ctx, conn)
		noError(t, "FetchExists false", err)
		equal(t, "FetchExists false", missing, false)

		cnt, err := gooq.Select1(db.Book.Id).From(db.Book).Using(d).FetchCount(ctx, conn)
		noError(t, "FetchCount", err)
		equal(t, "FetchCount", cnt, int64(len(books)))

		if _, err := gooq.Select1(db.Book.Id).From(db.Book).Where(db.Book.Id.EQ(missingID)).Using(d).FetchSingleInto[bookBrief](ctx, conn); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("FetchSingleInto empty err = %v, want sql.ErrNoRows", err)
		}
	})

	t.Run("Record.Field and set-op OrderBy/Limit", func(t *testing.T) {
		rec, err := gooq.Select(db.Book.Id, db.Book.Title).From(db.Book).Where(db.Book.Id.EQ(bookGo)).Using(d).FetchSingle(ctx, conn)
		noError(t, "dynamic Select FetchSingle", err)
		gotID, err := rec.Field(db.Book.Id)
		noError(t, "rec.Field(Id)", err)
		equal(t, "rec.Field(Id)", gotID, bookGo)
		gotTitle, err := rec.Field(db.Book.Title)
		noError(t, "rec.Field(Title)", err)
		if gotTitle == "" {
			t.Fatal("expected non-empty title")
		}

		q1 := gooq.Select1(db.Book.Id).From(db.Book).Where(db.Book.Id.EQ(bookGo))
		q2 := gooq.Select1(db.Book.Id).From(db.Book).Where(db.Book.Id.EQ(bookGo))
		combined, err := q1.UnionAll(q2).OrderBy(db.Book.Id.Desc()).Limit(1).Using(d).Fetch(ctx, conn)
		noError(t, "UnionAll OrderBy Limit", err)
		equal(t, "UnionAll Limit 1", len(combined), 1)
	})

	t.Run("ColumnsN, ReturningN, SetField/SetNull/SetSubquery, and partial ON CONFLICT", func(t *testing.T) {
		_, err := conn.ExecContext(ctx, `
			CREATE TABLE mr02_notes (
				id INTEGER PRIMARY KEY,
				slug TEXT NOT NULL,
				body TEXT,
				active INTEGER NOT NULL,
				score INTEGER NOT NULL
			)
		`)
		noError(t, "create mr02_notes", err)
		_, err = conn.ExecContext(ctx, `CREATE UNIQUE INDEX mr02_notes_active_slug ON mr02_notes (slug) WHERE body IS NOT NULL`)
		noError(t, "create partial index", err)

		notes := gooq.NewTable("mr02_notes")
		idCol := gooq.NewNumericField[int64](notes, "id")
		slugCol := gooq.NewStringField(notes, "slug")
		bodyCol := gooq.NewStringField(notes, "body")
		activeCol := gooq.NewNumericField[int64](notes, "active")
		scoreCol := gooq.NewNumericField[int64](notes, "score")

		inserted, err := gooq.InsertInto(notes).
			Columns5(idCol, slugCol, bodyCol, activeCol, scoreCol).
			Values(1, "hello", "v1", 1, 10).
			Values(2, "world", "v1", 1, 20).
			Returning2(idCol, slugCol).
			Using(d).
			Fetch(ctx, conn)
		noError(t, "Columns5 Returning2", err)
		equal(t, "inserted count", len(inserted), 2)

		// Partial-index ON CONFLICT ... WHERE ... DO UPDATE SET ... WHERE ...
		updated, ok, err := gooq.InsertInto(notes).
			Columns5(idCol, slugCol, bodyCol, activeCol, scoreCol).
			Values(3, "hello", "v2", 1, 50).
			OnConflict(slugCol).
			Where(bodyCol.IsNotNull()).
			DoUpdateSet(gooq.SetToExcluded(bodyCol)).
			Set(scoreCol.Set(50)).
			Where(scoreCol.LT(40)).
			Returning2(bodyCol, scoreCol).
			Using(d).
			FetchOptional(ctx, conn)
		noError(t, "partial ON CONFLICT", err)
		equal(t, "partial ON CONFLICT matched", ok, true)
		body, score := updated.Unpack()
		equal(t, "updated body", body, "v2")
		equal(t, "updated score", score, int64(50))

		// SetField, SetNull, SetSubquery
		maxScoreSub := gooq.Select1(gooq.Max(scoreCol)).From(notes)
		updRec, err := gooq.Update(notes).
			Set(bodyCol.SetNull()).
			Set(scoreCol.SetSubquery(maxScoreSub)).
			Where(idCol.EQ(2)).
			Returning(idCol, scoreCol).
			Using(d).
			FetchSingle(ctx, conn)
		noError(t, "Update SetNull + SetSubquery", err)
		gotScore, err := updRec.Field(scoreCol)
		noError(t, "updRec.Field(scoreCol)", err)
		equal(t, "updated score from subquery", gotScore, int64(50))

		// Delete Returning1 with alias colliding with another column name preserves the expression
		delAliased, err := gooq.DeleteFrom(notes).
			Where(idCol.EQ(2)).
			Returning1(slugCol.As("body")).
			Using(d).
			FetchSingle(ctx, conn)
		noError(t, "Delete Returning1 aliased", err)
		equal(t, "deleted aliased slug", delAliased.Unpack(), "world")
	})
}
