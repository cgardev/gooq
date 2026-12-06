package integration

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/cgardev/gooq"
)

func TestMR03DBClientTxAndBatchPostgres(t *testing.T) {
	requireDatabase(t)
	ctx := context.Background()
	rawDB := sharedDB

	_, err := rawDB.ExecContext(ctx, `
		DROP TABLE IF EXISTS mr03_child, mr03_parent, mr03_tenant_items;
		CREATE TABLE mr03_parent (
			id BIGINT PRIMARY KEY,
			code TEXT NOT NULL UNIQUE,
			score INT NOT NULL CHECK (score >= 0)
		);
		CREATE TABLE mr03_child (
			id BIGINT PRIMARY KEY,
			parent_id BIGINT NOT NULL REFERENCES mr03_parent(id)
		);
		CREATE TABLE mr03_tenant_items (
			id BIGINT PRIMARY KEY,
			name TEXT NOT NULL
		);
	`)
	noError(t, "setup pg mr03 tables", err)
	t.Cleanup(func() {
		_, _ = rawDB.ExecContext(context.Background(), `DROP TABLE IF EXISTS mr03_child, mr03_parent, mr03_tenant_items`)
	})

	runMR03Suite(t, ctx, rawDB, gooq.Postgres())
}

func TestMR03DBClientTxAndBatchSQLite(t *testing.T) {
	ctx, rawDB := sqliteLibrary(t)
	_, err := rawDB.ExecContext(ctx, `
		PRAGMA foreign_keys = ON;
		CREATE TABLE mr03_parent (
			id INTEGER PRIMARY KEY,
			code TEXT NOT NULL UNIQUE,
			score INTEGER NOT NULL CHECK (score >= 0)
		);
		CREATE TABLE mr03_child (
			id INTEGER PRIMARY KEY,
			parent_id INTEGER NOT NULL REFERENCES mr03_parent(id)
		);
		CREATE TABLE mr03_tenant_items (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL
		);
	`)
	noError(t, "setup sqlite mr03 tables", err)

	runMR03Suite(t, ctx, rawDB, gooq.SQLite())
}

func runMR03Suite(t *testing.T, ctx context.Context, rawDB *sql.DB, d gooq.Dialect) {
	t.Helper()

	parent := gooq.NewTable("mr03_parent")
	pID := gooq.NewNumericField[int64](parent, "id")
	pCode := gooq.NewStringField(parent, "code")
	pScore := gooq.NewNumericField[int64](parent, "score")

	child := gooq.NewTable("mr03_child")
	cID := gooq.NewNumericField[int64](child, "id")
	cParentID := gooq.NewNumericField[int64](child, "parent_id")

	logicalItems := gooq.NewTable("items")
	itemID := gooq.NewNumericField[int64](logicalItems, "id")
	itemName := gooq.NewStringField(logicalItems, "name")

	var hookEvents int
	client := gooq.New(rawDB, d, gooq.WithHooks(gooq.ExecuteHookFuncs{
		AfterFunc: func(_ context.Context, ev gooq.ExecuteEvent) {
			hookEvents++
		},
	}))

	t.Run("nested SAVEPOINT transactions and TxResult", func(t *testing.T) {
		count, err := client.TxResult(ctx, func(tx *gooq.DB) (int64, error) {
			// No .Using(d) needed — *gooq.DB propagates dialect automatically.
			_, err := gooq.InsertInto(parent).
				Columns3(pID, pCode, pScore).
				Values(1, "p1", 10).
				Execute(ctx, tx)
			if err != nil {
				return 0, err
			}

			// Inner savepoint inserts row 2 and fails -> rolled back to savepoint!
			innerErr := tx.Tx(ctx, func(sp *gooq.DB) error {
				_, err := gooq.InsertInto(parent).
					Columns3(pID, pCode, pScore).
					Values(2, "p2-rolled-back", 20).
					Execute(ctx, sp)
				if err != nil {
					return err
				}
				return errors.New("abort inner savepoint")
			})
			if innerErr == nil {
				t.Fatal("expected inner savepoint error")
			}

			// Second inner savepoint succeeds and returns typed result.
			insertedID, err := tx.TxResult(ctx, func(sp *gooq.DB) (int64, error) {
				row, err := gooq.InsertInto(parent).
					Columns3(pID, pCode, pScore).
					Values(3, "p3-committed", 30).
					Returning1(pID).
					FetchSingle(ctx, sp)
				if err != nil {
					return 0, err
				}
				return row.Unpack(), nil
			})
			if err != nil {
				return 0, err
			}
			equal(t, "inner TxResult id", insertedID, int64(3))

			return gooq.Select1(pID).From(parent).FetchCount(ctx, tx)
		})
		noError(t, "nested TxResult", err)
		equal(t, "committed row count", count, int64(2))

		existsRolled, err := gooq.Select1(pID).From(parent).Where(pID.EQ(2)).FetchExists(ctx, client)
		noError(t, "check rolled-back row", err)
		equal(t, "rolled-back row absent", existsRolled, false)
	})

	t.Run("real SQLSTATE and SQLite error translation", func(t *testing.T) {
		// Unique violation
		_, err := gooq.InsertInto(parent).Columns3(pID, pCode, pScore).Values(10, "p1", 5).Execute(ctx, client)
		if !errors.Is(err, gooq.ErrUniqueViolation) {
			t.Errorf("unique err = %v, want ErrUniqueViolation", err)
		}

		// Check violation
		_, err = gooq.InsertInto(parent).Columns3(pID, pCode, pScore).Values(11, "neg", -1).Execute(ctx, client)
		if !errors.Is(err, gooq.ErrCheckViolation) {
			t.Errorf("check err = %v, want ErrCheckViolation", err)
		}

		// Not-null violation
		_, err = gooq.InsertInto(parent).Set(pID.Set(12)).Set(pCode.SetNull()).Set(pScore.Set(1)).Execute(ctx, client)
		if !errors.Is(err, gooq.ErrNotNullViolation) {
			t.Errorf("not-null err = %v, want ErrNotNullViolation", err)
		}

		// Foreign key violation (both Exec and RETURNING Fetch cursor finish)
		_, err = gooq.InsertInto(child).Columns2(cID, cParentID).Values(1, 9999).Execute(ctx, client)
		if !errors.Is(err, gooq.ErrForeignKeyViolation) {
			t.Errorf("fk err = %v, want ErrForeignKeyViolation", err)
		}
		_, err = gooq.InsertInto(child).Columns2(cID, cParentID).Values(2, 9999).Returning1(cID).Fetch(ctx, client)
		if !errors.Is(err, gooq.ErrForeignKeyViolation) {
			t.Errorf("fk returning err = %v, want ErrForeignKeyViolation", err)
		}
	})

	t.Run("RenderMapping, BatchBind, and chunked BulkInsert", func(t *testing.T) {
		tenantClient := client.WithRenderMapping(gooq.RenderMapping{
			Tables: map[string]string{"items": "mr03_tenant_items"},
		})

		tmpl := gooq.InsertInto(logicalItems).Columns2(itemID, itemName).Values(int64(0), "")
		res, err := gooq.BatchBind(ctx, tenantClient, tmpl,
			[]any{int64(1), "one"},
			[]any{int64(2), "two"},
		)
		noError(t, "BatchBind", err)
		equal(t, "BatchBind results", len(res), 2)

		type item struct {
			id   int64
			name string
		}
		batch := make([]item, 10)
		for i := range batch {
			batch[i] = item{id: int64(100 + i), name: "bulk"}
		}
		affected, err := gooq.BulkInsert(
			ctx,
			tenantClient,
			logicalItems,
			[]gooq.AnyField{itemID, itemName},
			batch,
			func(it item) []any { return []any{it.id, it.name} },
			gooq.WithChunkSize(3),
		)
		noError(t, "BulkInsert", err)
		equal(t, "BulkInsert affected", affected, int64(10))

		total, err := gooq.Select1(itemID).From(logicalItems).FetchCount(ctx, tenantClient)
		noError(t, "mapped FetchCount", err)
		equal(t, "tenant total rows", total, int64(12))

		if hookEvents == 0 {
			t.Error("expected ExecuteHook to observe executions")
		}
	})

	t.Run("WithTxResult on *sql.DB", func(t *testing.T) {
		got, err := gooq.WithTxResult(ctx, rawDB, func(tx *sql.Tx) (int64, error) {
			return gooq.Select1(pID).From(parent).Using(d).FetchCount(ctx, tx)
		})
		noError(t, "WithTxResult", err)
		equal(t, "WithTxResult count", got, int64(2))
	})
}
