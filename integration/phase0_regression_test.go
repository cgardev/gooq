package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cgardev/gooq"
	"github.com/cgardev/gooq/integration/internal/db"
)

func TestPostgresPhase0Regressions(t *testing.T) {
	ctx, tx := library(t)

	t.Run("CASE typed binds, widening, JSONB, and TIMESTAMP WITHOUT TIME ZONE", func(t *testing.T) {
		caseI64, err := gooq.Select1(gooq.Case[int64]().When(gooq.True(), 42).Else(0).End()).FetchSingle(ctx, tx)
		noError(t, "PG CASE[int64]", err)
		equal(t, "PG CASE[int64]", caseI64.V1, int64(42))

		caseU32, err := gooq.Select1(gooq.Case[uint32]().When(gooq.True(), 42).Else(0).End()).FetchSingle(ctx, tx)
		noError(t, "PG CASE[uint32]", err)
		equal(t, "PG CASE[uint32]", caseU32.V1, uint32(42))

		type pageCount int64
		caseNamed, err := gooq.Select1(gooq.Case[pageCount]().When(gooq.True(), 42).Else(0).End()).FetchSingle(ctx, tx)
		noError(t, "PG CASE[pageCount]", err)
		equal(t, "PG CASE[pageCount]", caseNamed.V1, pageCount(42))

		caseNullByte, err := gooq.Select1(gooq.Case[sql.NullByte]().When(gooq.True(), sql.NullByte{Byte: 7, Valid: true}).Else(sql.NullByte{}).End()).FetchSingle(ctx, tx)
		noError(t, "PG CASE[sql.NullByte]", err)
		if !caseNullByte.V1.Valid || caseNullByte.V1.Byte != 7 {
			t.Fatalf("PG CASE[sql.NullByte] = %+v, want {7 true}", caseNullByte.V1)
		}

		caseElseNull, err := gooq.Select1(gooq.Case[int64]().When(gooq.True(), 42).ElseField(gooq.Raw[int64]("NULL")).End()).FetchSingle(ctx, tx)
		noError(t, "PG CASE[int64] ELSE NULL", err)
		equal(t, "PG CASE[int64] ELSE NULL", caseElseNull.V1, int64(42))

		caseWide, err := gooq.Select1(gooq.Case[int64]().When(gooq.True(), 1<<31).ElseField(db.Book.PageCount).End()).From(db.Book).Limit(1).FetchSingle(ctx, tx)
		noError(t, "PG CASE[int64] widening with int4 PageCount", err)
		equal(t, "PG CASE[int64] widening", caseWide.V1, int64(1<<31))

		caseJSONMixed, err := gooq.Select1(gooq.Case[json.RawMessage]().When(gooq.True(), json.RawMessage(`{"a":1}`)).ElseField(db.Book.Attributes).End()).From(db.Book).Limit(1).FetchSingle(ctx, tx)
		noError(t, "PG CASE[json.RawMessage] mixed with JSONB", err)
		if !strings.Contains(string(caseJSONMixed.V1), `"a"`) {
			t.Fatalf("PG CASE[json.RawMessage] mixed = %s", string(caseJSONMixed.V1))
		}

		caseJSONLit, err := gooq.Select1(gooq.Case[json.RawMessage]().When(gooq.True(), json.RawMessage(`{"a":1}`)).Else(json.RawMessage(`{"b":2}`)).End()).FetchSingle(ctx, tx)
		noError(t, "PG CASE[json.RawMessage] all-literal", err)
		if !strings.Contains(string(caseJSONLit.V1), `"a"`) {
			t.Fatalf("PG CASE[json.RawMessage] all-literal = %s", string(caseJSONLit.V1))
		}

		caseJSONNull, err := gooq.Select1(gooq.Case[json.RawMessage]().When(gooq.False(), json.RawMessage(`{"a":1}`)).ElseField(gooq.Raw[json.RawMessage]("NULL")).End()).FetchSingle(ctx, tx)
		noError(t, "PG CASE[json.RawMessage] NULL", err)
		if caseJSONNull.V1 != nil {
			t.Fatalf("PG CASE[json.RawMessage] NULL = %q, want nil", string(caseJSONNull.V1))
		}

		_, err = tx.ExecContext(ctx, `SAVEPOINT sp_tz; SET LOCAL TIME ZONE 'America/New_York'; CREATE TEMP TABLE r_ts_notz (ts TIMESTAMP WITHOUT TIME ZONE); INSERT INTO r_ts_notz VALUES ('2025-06-01 12:00:00')`)
		noError(t, "setup r_ts_notz", err)
		tsTbl := gooq.NewTable("r_ts_notz")
		tsCol := gooq.NewTemporalField(tsTbl, "ts")
		directTS, err := gooq.Select1(tsCol).From(tsTbl).FetchSingle(ctx, tx)
		noError(t, "direct TIMESTAMP WITHOUT TIME ZONE", err)
		caseTS, err := gooq.Select1(gooq.Case[time.Time]().When(gooq.False(), time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)).ElseField(tsCol).End()).From(tsTbl).FetchSingle(ctx, tx)
		noError(t, "CASE[time.Time] ELSE TIMESTAMP WITHOUT TIME ZONE", err)
		if !caseTS.V1.Equal(directTS.V1) {
			t.Fatalf("CASE[time.Time] shifted timestamp: got %v, direct %v", caseTS.V1, directTS.V1)
		}
		_, err = tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT sp_tz; RELEASE SAVEPOINT sp_tz`)
		noError(t, "restore tz savepoint", err)
	})

	t.Run("Contains under standard_conforming_strings=off", func(t *testing.T) {
		_, err := tx.ExecContext(ctx, `SAVEPOINT sp_scs; CREATE TEMP TABLE r_scs (title TEXT); INSERT INTO r_scs VALUES ('10% off'), ('100 off'); SET LOCAL standard_conforming_strings = off`)
		noError(t, "setup r_scs", err)
		scsTbl := gooq.NewTable("r_scs")
		scsTitle := gooq.NewStringField(scsTbl, "title")
		rows, err := gooq.Select1(scsTitle).From(scsTbl).Where(scsTitle.Contains("10%")).Fetch(ctx, tx)
		noError(t, "Contains under standard_conforming_strings=off", err)
		if len(rows) != 1 || rows[0].V1 != "10% off" {
			t.Fatalf("rows = %+v, want [10%% off]", rows)
		}
		_, err = tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT sp_scs; RELEASE SAVEPOINT sp_scs`)
		noError(t, "restore scs savepoint", err)
	})

	t.Run("Union wraps limited arms", func(t *testing.T) {
		q1 := gooq.Select1(db.Book.Title).From(db.Book).OrderBy(db.Book.Title.Asc()).Limit(1)
		q2 := gooq.Select1(db.Book.Title).From(db.Book).OrderBy(db.Book.Title.Desc()).Limit(1)
		rows, err := q1.Union(q2).Fetch(ctx, tx)
		noError(t, "PG Union with limited arms", err)
		equal(t, "PG Union rows", len(rows), 2)
	})

	t.Run("WithTx releases connection on runtime.Goexit", func(t *testing.T) {
		poolDB, err := sql.Open("pgx", sharedDSN)
		noError(t, "open poolDB", err)
		defer poolDB.Close()
		poolDB.SetMaxOpenConns(1)

		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = gooq.WithTx(ctx, poolDB, func(_ *sql.Tx) error {
				runtime.Goexit()
				return nil
			})
		}()
		<-done

		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		noError(t, "ping after WithTx Goexit", poolDB.PingContext(pingCtx))
	})
}

func TestSQLitePhase0Regressions(t *testing.T) {
	t.Run("Greatest Least, Union limited arms, and JSON TEXT/numeric/NULL scanning", func(t *testing.T) {
		ctx, conn := sqliteLibrary(t)

		glRec, err := gooq.Select2(
			gooq.Greatest(db.Book.Price, 40.0),
			gooq.Least(db.Book.Price, 35.0),
		).From(db.Book).Where(db.Book.Id.EQ(bookGo)).Using(gooq.SQLite()).FetchSingle(ctx, conn)
		noError(t, "SQLite Greatest/Least", err)
		equal(t, "Greatest", glRec.V1, 40.0)
		equal(t, "Least", glRec.V2, 35.0)

		q1 := gooq.Select1(db.Book.Title).From(db.Book).OrderBy(db.Book.Title.Asc()).Limit(1)
		q2 := gooq.Select1(db.Book.Title).From(db.Book).OrderBy(db.Book.Title.Desc()).Limit(1)
		uRows, err := q1.Union(q2).Using(gooq.SQLite()).Fetch(ctx, conn)
		noError(t, "SQLite Union limited arms", err)
		equal(t, "SQLite Union rows", len(uRows), 2)

		_, err = conn.ExecContext(ctx, `UPDATE book SET attributes = '{"x":3}'`)
		noError(t, "store JSON TEXT", err)
		direct, err := gooq.Select1(db.Book.Attributes).From(db.Book).Limit(1).Using(gooq.SQLite()).FetchSingle(ctx, conn)
		noError(t, "SQLite direct Attributes", err)
		equal(t, "SQLite direct Attributes", string(direct.V1), `{"x":3}`)

		caseJSON, err := gooq.Select1(gooq.Case[json.RawMessage]().WhenField(gooq.True(), db.Book.Attributes).Else(json.RawMessage(`{"b":2}`)).End()).From(db.Book).Limit(1).Using(gooq.SQLite()).FetchSingle(ctx, conn)
		noError(t, "SQLite Case[json.RawMessage] TEXT", err)
		equal(t, "SQLite Case[json.RawMessage] TEXT", string(caseJSON.V1), `{"x":3}`)

		_, err = conn.ExecContext(ctx, `CREATE TABLE r_json_num (id INTEGER, j JSON)`)
		noError(t, "create r_json_num", err)
		_, err = conn.ExecContext(ctx, `INSERT INTO r_json_num VALUES (1, ?), (2, ?), (3, NULL)`, "42", "1.25")
		noError(t, "insert JSON scalars", err)
		jTbl := gooq.NewTable("r_json_num")
		jID := gooq.NewNumericField[int64](jTbl, "id")
		jCol := gooq.NewJSONField(jTbl, "j")
		jRows, err := gooq.Select1(gooq.Case[json.RawMessage]().WhenField(gooq.True(), jCol).Else(json.RawMessage(`0`)).End()).From(jTbl).OrderBy(jID.Asc()).Using(gooq.SQLite()).Fetch(ctx, conn)
		noError(t, "SQLite Case[json.RawMessage] numeric/NULL", err)
		if len(jRows) != 3 || string(jRows[0].V1) != "42" || string(jRows[1].V1) != "1.25" || jRows[2].V1 != nil {
			t.Fatalf("SQLite JSON rows = %q, %q, %v", string(jRows[0].V1), string(jRows[1].V1), jRows[2].V1)
		}
	})

	t.Run("default SQLite connection (no _time_format) Case[time.Time]", func(t *testing.T) {
		ctx := context.Background()
		rawDB, err := sql.Open("sqlite", ":memory:")
		noError(t, "open default sqlite", err)
		defer rawDB.Close()

		tUTC := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
		for _, tc := range []struct {
			name string
			val  time.Time
		}{
			{"UTC", tUTC},
			{"time.Now monotonic", time.Now()},
			{"fixed offset", time.Date(2024, 6, 15, 10, 20, 30, 123456000, time.FixedZone("", 3600))},
			{"named Nepal", time.Date(2024, 6, 15, 10, 20, 30, 0, time.FixedZone("Nepal", 20700))},
			{"named m=local", time.Date(2024, 6, 15, 10, 20, 30, 0, time.FixedZone("m=local", 20700))},
		} {
			rec, err := gooq.Select1(gooq.Case[time.Time]().When(gooq.True(), tc.val).Else(tUTC).End()).Using(gooq.SQLite()).FetchSingle(ctx, rawDB)
			noError(t, "default sqlite Case[time.Time] "+tc.name, err)
			if !rec.V1.Equal(tc.val) {
				t.Fatalf("default sqlite %s = %v, want %v", tc.name, rec.V1, tc.val)
			}
		}

		_, err = gooq.Select1(gooq.Raw[time.Time]("'2024-01-02 m=garbage'")).Using(gooq.SQLite()).FetchSingle(ctx, rawDB)
		if err == nil {
			t.Fatalf("expected scan error for malformed timestamp text, got nil")
		}
	})
}
