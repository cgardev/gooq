package gooq

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// batchRecordingDB is a minimal Querier that records each executed query and
// its arguments, returning a sentinel result per call. It backs the BatchExec
// unit tests without a real database.
type batchRecordingDB struct {
	queries []string
	args    [][]any
	failAt  int // one-based index of the call that should fail; 0 disables
	calls   int
}

func (r *batchRecordingDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return nil, errors.New("not used")
}

func (r *batchRecordingDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	r.calls++
	if r.failAt != 0 && r.calls == r.failAt {
		return nil, errors.New("exec failed")
	}
	r.queries = append(r.queries, query)
	r.args = append(r.args, args)
	return batchFakeResult{}, nil
}

// batchFakeResult is a no-op sql.Result.
type batchFakeResult struct{}

func (batchFakeResult) LastInsertId() (int64, error) { return 0, nil }
func (batchFakeResult) RowsAffected() (int64, error) { return 0, nil }

func TestBatchExecRunsAllSteps(t *testing.T) {
	db := &batchRecordingDB{}
	results, err := BatchExec(
		context.Background(),
		db,
		InsertInto(Book).Columns(Book.Title).Values("Go"),
		Update(Book).Set(Book.Price.Set(10)).Where(Book.ID.EQ(1)),
		DeleteFrom(Book).Where(Book.ID.EQ(2)),
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("results = %d, want 3", len(results))
	}
	if len(db.queries) != 3 {
		t.Fatalf("executed %d queries, want 3", len(db.queries))
	}
}

func TestBatchExecStopsOnError(t *testing.T) {
	db := &batchRecordingDB{failAt: 2}
	results, err := BatchExec(
		context.Background(),
		db,
		InsertInto(Book).Columns(Book.Title).Values("Go"),
		Update(Book).Set(Book.Price.Set(10)).Where(Book.ID.EQ(1)),
		DeleteFrom(Book).Where(Book.ID.EQ(2)),
	)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if len(results) != 1 {
		t.Fatalf("results = %d, want 1 (only the first step before the failure)", len(results))
	}
	if db.calls != 2 {
		t.Fatalf("calls = %d, want 2 (stopped after the failing step)", db.calls)
	}
}

func TestBatchExecRenderErrorStops(t *testing.T) {
	db := &batchRecordingDB{}
	// A DELETE ... USING rendered for SQLite produces a deferred render error,
	// which BatchExec surfaces without executing the offending statement.
	_, err := BatchExec(
		context.Background(),
		db,
		DeleteFrom(Book).UsingTable(Author).Where(Book.AuthorID.EQField(Author.ID)).Using(SQLite()),
	)
	if !errors.Is(err, ErrUsingUnsupported) {
		t.Fatalf("err = %v, want ErrUsingUnsupported", err)
	}
	if db.calls != 0 {
		t.Fatalf("calls = %d, want 0 (nothing executed)", db.calls)
	}
}

func TestBatchBindPreparedAndUnprepared(t *testing.T) {
	ctx := context.Background()
	tmpl := InsertInto(Book).Columns2(Book.Title, Book.Price).Values("", 0.0)

	t.Run("unprepared Querier", func(t *testing.T) {
		db := &batchRecordingDB{}
		res, err := BatchBind(ctx, db, tmpl,
			[]any{"Go", 29.0},
			[]any{"Rust", 35.0},
		)
		if err != nil {
			t.Fatalf("BatchBind err: %v", err)
		}
		if len(res) != 2 || len(db.queries) != 2 {
			t.Fatalf("res=%d queries=%d, want 2", len(res), len(db.queries))
		}
		// Mismatched arg count fails fast.
		if _, err := BatchBind(ctx, db, tmpl, []any{"only-one"}); !errors.Is(err, ErrColumnValueMismatch) {
			t.Errorf("mismatch err = %v, want ErrColumnValueMismatch", err)
		}
	})

	t.Run("prepared via *gooq.DB fires hooks", func(t *testing.T) {
		resetFake()
		raw := openFakeDB()
		defer raw.Close()

		var hookCount int
		client := New(raw, SQLite(), WithHooks(ExecuteHookFuncs{
			AfterFunc: func(_ context.Context, ev ExecuteEvent) {
				hookCount++
			},
		}))

		res, err := BatchBind(ctx, client, tmpl,
			[]any{"A", 1.0},
			[]any{"B", 2.0},
			[]any{"C", 3.0},
		)
		if err != nil {
			t.Fatalf("BatchBind prepared err: %v", err)
		}
		if len(res) != 3 || hookCount != 3 {
			t.Fatalf("res=%d hooks=%d, want 3/3", len(res), hookCount)
		}
		if _, err := BatchBind(ctx, client, tmpl, []any{"bad"}); !errors.Is(err, ErrColumnValueMismatch) {
			t.Errorf("prepared mismatch err = %v, want ErrColumnValueMismatch", err)
		}
		if res, err := BatchBind(ctx, client, tmpl); err != nil || len(res) != 0 {
			t.Errorf("empty argSets = (%d, %v)", len(res), err)
		}
	})

	t.Run("guards", func(t *testing.T) {
		if _, err := BatchBind(ctx, nil, tmpl); !errors.Is(err, ErrNilDB) {
			t.Errorf("nil db err = %v, want ErrNilDB", err)
		}
		var typedNilDB *sql.DB
		if _, err := BatchBind(ctx, New(typedNilDB, SQLite()), tmpl, []any{"A", 1.0}); !errors.Is(err, ErrNilDB) {
			t.Errorf("typed-nil *sql.DB err = %v, want ErrNilDB", err)
		}
		if _, err := BatchBind(ctx, &batchRecordingDB{}, nil); !errors.Is(err, ErrNilOperand) {
			t.Errorf("nil stmt err = %v, want ErrNilOperand", err)
		}
		if _, err := BatchBind(ctx, failingQuerier{err: &fakeSQLiteErr{code: 1555}}, tmpl, []any{"A", 1.0}); !errors.Is(err, ErrUniqueViolation) {
			t.Errorf("unprepared error translation err = %v, want ErrUniqueViolation", err)
		}
	})
}

func TestBulkInsertChunkingAndGuards(t *testing.T) {
	ctx := context.Background()
	type item struct {
		title string
		price float64
	}
	items := []item{{"A", 1}, {"B", 2}, {"C", 3}, {"D", 4}, {"E", 5}}
	cols := []AnyField{Book.Title, Book.Price}
	rowFn := func(it item) []any { return []any{it.title, it.price} }

	db := &batchRecordingDB{}
	client := New(db, SQLite())

	_, err := BulkInsert(ctx, client, Book, cols, items, rowFn, WithChunkSize(2))
	if err != nil {
		t.Fatalf("BulkInsert err: %v", err)
	}
	if len(db.queries) != 3 {
		t.Fatalf("chunks = %d, want 3 (2+2+1)", len(db.queries))
	}
	if len(db.args[0]) != 4 || len(db.args[1]) != 4 || len(db.args[2]) != 2 {
		t.Errorf("chunk arg counts = %d/%d/%d, want 4/4/2", len(db.args[0]), len(db.args[1]), len(db.args[2]))
	}

	// Empty items executes zero queries.
	db2 := &batchRecordingDB{}
	if n, err := BulkInsert(ctx, db2, Book, cols, []item(nil), rowFn); err != nil || n != 0 || db2.calls != 0 {
		t.Fatalf("empty BulkInsert = (%d, %v, calls=%d)", n, err, db2.calls)
	}

	// Validation guards
	if _, err := BulkInsert(ctx, nil, Book, cols, items, rowFn); !errors.Is(err, ErrNilDB) {
		t.Errorf("nil db err = %v, want ErrNilDB", err)
	}
	if _, err := BulkInsert(ctx, db2, nil, cols, items, rowFn); !errors.Is(err, ErrNilTable) {
		t.Errorf("nil table err = %v, want ErrNilTable", err)
	}
	if _, err := BulkInsert(ctx, db2, Book, nil, items, rowFn); !errors.Is(err, ErrEmptyInsert) {
		t.Errorf("empty cols err = %v, want ErrEmptyInsert", err)
	}
	if _, err := BulkInsert(ctx, db2, Book, []AnyField{nil}, items, rowFn); !errors.Is(err, ErrNilOperand) {
		t.Errorf("nil col err = %v, want ErrNilOperand", err)
	}
	if _, err := BulkInsert(ctx, db2, Book, cols, items, nil); !errors.Is(err, ErrNilOperand) {
		t.Errorf("nil rowFn err = %v, want ErrNilOperand", err)
	}
	if _, err := BulkInsert(ctx, db2, Book, cols, items, rowFn, WithChunkSize(0)); !errors.Is(err, ErrInvalidChunkSize) {
		t.Errorf("chunkSize=0 err = %v, want ErrInvalidChunkSize", err)
	}
	if _, err := BulkInsert(ctx, db2, Book, cols, items, func(item) []any { return []any{"short"} }); !errors.Is(err, ErrColumnValueMismatch) {
		t.Errorf("short row err = %v, want ErrColumnValueMismatch", err)
	}
	noRowsDB := noRowsResultQuerier{}
	if _, err := BulkInsert(ctx, noRowsDB, Book, cols, items[:1], rowFn); err == nil {
		t.Errorf("expected RowsAffected error from ResultNoRows, got nil")
	}
}

type noRowsResultQuerier struct{}

func (noRowsResultQuerier) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errors.New("unused")
}
func (noRowsResultQuerier) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return errRowsAffectedResult{}, nil
}

type errRowsAffectedResult struct{}

func (errRowsAffectedResult) LastInsertId() (int64, error) { return 0, errors.New("no id") }
func (errRowsAffectedResult) RowsAffected() (int64, error) { return 0, errors.New("no rows affected") }
