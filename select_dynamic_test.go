package gooq

import (
	"context"
	"database/sql/driver"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestSelectDynamicGolden confirms that the dynamic Select renders exactly the
// SQL its typed SelectN counterpart would render for the same projection, and
// that the run-time projection composes with the full clause chain.
func TestSelectDynamicGolden(t *testing.T) {
	t.Run("plain columns render like the typed constructor", func(t *testing.T) {
		checkSQL(t,
			Select(Book.ID, Book.Title).From(Book),
			`SELECT "book"."id", "book"."title" FROM "book"`,
			nil,
		)
	})

	t.Run("empty projection renders SELECT *", func(t *testing.T) {
		checkSQL(t,
			Select().From(Book).Where(Book.Price.GT(10)),
			`SELECT * FROM "book" WHERE "book"."price" > $1`,
			[]any{float64(10)},
		)
	})

	t.Run("run-time arity composes with aliases and GROUP BY", func(t *testing.T) {
		groupColumns := []Field[string]{
			Raw[string]("COALESCE(payload->>'kind', '')"),
			Book.Title,
		}
		fields := []AnyField{CountStar().As("total")}
		groupBy := make([]AnyField, 0, len(groupColumns))
		for i, column := range groupColumns {
			fields = append(fields, column.As("dim_"+string(rune('0'+i))))
			groupBy = append(groupBy, column)
		}
		checkSQL(t,
			Select(fields...).From(Book).GroupBy(groupBy...),
			`SELECT COUNT(*) AS "total", COALESCE(payload->>'kind', '') AS "dim_0", `+
				`"book"."title" AS "dim_1" FROM "book" `+
				`GROUP BY COALESCE(payload->>'kind', ''), "book"."title"`,
			nil,
		)
	})

	t.Run("distinct and order compose", func(t *testing.T) {
		checkSQL(t,
			Select(Book.Title).Distinct().From(Book).OrderBy(Book.Title.Asc()),
			`SELECT DISTINCT "book"."title" FROM "book" ORDER BY "book"."title" ASC`,
			nil,
		)
	})
}

// TestSelectDynamicFetch confirms that dynamic Record rows carry the projected
// fields' Go element types, that names resolve through the projection aliases,
// and that the typed accessors convert stored values like the reference
// Record.get(..., Class) contract.
func TestSelectDynamicFetch(t *testing.T) {
	resetFake()
	db := openFakeDB()
	defer db.Close()

	instant := time.Date(2024, 6, 1, 10, 0, 0, 0, time.UTC)
	queueRows(
		[]string{"id", "title", "created_at"},
		[]driver.Value{int64(7), "Go", instant},
	)

	createdAt := NewField[time.Time](Book.TableImpl, "created_at")
	records, err := Select(Book.ID, Book.Title.As("title"), createdAt).
		From(Book).
		Fetch(context.Background(), db)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	record := records[0]

	if record.Size() != 3 {
		t.Errorf("Size = %d, want 3", record.Size())
	}
	if !reflect.DeepEqual(record.Columns(), []string{"id", "title", "created_at"}) {
		t.Errorf("Columns = %v", record.Columns())
	}
	if got, ok := record.Get(0).(int64); !ok || got != 7 {
		t.Errorf("Get(0) = %#v, want int64(7)", record.Get(0))
	}
	if got, ok := record.GetByName("TITLE").(string); !ok || got != "Go" {
		t.Errorf(`GetByName("TITLE") = %#v, want "Go"`, record.GetByName("TITLE"))
	}
	if got, ok := record.Get(2).(time.Time); !ok || !got.Equal(instant) {
		t.Errorf("Get(2) = %#v, want %v", record.Get(2), instant)
	}
	if record.Get(3) != nil || record.Get(-1) != nil {
		t.Errorf("out-of-range Get should be nil")
	}
	if record.GetByName("missing") != nil {
		t.Errorf(`GetByName("missing") should be nil`)
	}

	title, err := Value[string](record, "title")
	if err != nil || title != "Go" {
		t.Errorf("Value[string] = %q, %v", title, err)
	}
	idAsInt, err := Value[int32](record, "id")
	if err != nil || idAsInt != 7 {
		t.Errorf("Value[int32] = %d, %v; want numeric conversion to 7", idAsInt, err)
	}
	when, err := ValueAt[time.Time](record, 2)
	if err != nil || !when.Equal(instant) {
		t.Errorf("ValueAt[time.Time] = %v, %v", when, err)
	}
	if _, err := Value[string](record, "missing"); err == nil {
		t.Errorf("Value on an unknown column should error")
	}
	if _, err := ValueAt[string](record, 9); err == nil {
		t.Errorf("ValueAt out of range should error")
	}
	if _, err := Value[time.Time](record, "title"); err == nil {
		t.Errorf("Value with an inconvertible type should error")
	}
}

// TestSelectDynamicFetchAllColumns confirms the SELECT * path: column names
// come from the result set and values carry the driver's native representation,
// with []byte relaxing to string through the typed accessors.
func TestSelectDynamicFetchAllColumns(t *testing.T) {
	resetFake()
	db := openFakeDB()
	defer db.Close()

	queueRows(
		[]string{"id", "title"},
		[]driver.Value{int64(1), []byte("Go")},
		[]driver.Value{int64(2), nil},
	)

	records, err := Select().From(Book).Fetch(context.Background(), db)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2", len(records))
	}

	if !reflect.DeepEqual(records[0].Columns(), []string{"id", "title"}) {
		t.Errorf("Columns = %v", records[0].Columns())
	}
	title, err := Value[string](records[0], "title")
	if err != nil || title != "Go" {
		t.Errorf("Value[string] over []byte = %q, %v", title, err)
	}
	if records[1].GetByName("title") != nil {
		t.Errorf("NULL column should be nil, got %#v", records[1].GetByName("title"))
	}
	nullTitle, err := Value[string](records[1], "title")
	if err != nil || nullTitle != "" {
		t.Errorf("Value[string] over NULL = %q, %v; want zero value", nullTitle, err)
	}
}

// TestSelectDynamicNullableProjection confirms that a pointer element type
// carries SQL NULL as a nil pointer, while a non-nullable element type
// surfaces the scan error exactly as the typed constructors do.
func TestSelectDynamicNullableProjection(t *testing.T) {
	resetFake()
	db := openFakeDB()
	defer db.Close()

	nullableTitle := NewField[*string](Book.TableImpl, "title")
	queueRows([]string{"title"}, []driver.Value{nil})
	records, err := Select(nullableTitle).From(Book).Fetch(context.Background(), db)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got, ok := records[0].Get(0).(*string); !ok || got != nil {
		t.Errorf("Get(0) = %#v, want nil *string", records[0].Get(0))
	}

	queueRows([]string{"title"}, []driver.Value{nil})
	_, err = Select(Book.Title).From(Book).Fetch(context.Background(), db)
	if err == nil || !strings.Contains(err.Error(), "Scan") {
		t.Errorf("scanning NULL into a non-nullable element should surface the scan error, got %v", err)
	}
}

// TestSelectDynamicSetOperations confirms that dynamic queries compose through
// set operations over the same Record row shape.
func TestSelectDynamicSetOperations(t *testing.T) {
	checkSQL(t,
		Select(Book.Title).From(Book).Union(Select(Author.Name.As("title")).From(Author)),
		`SELECT "book"."title" FROM "book" UNION SELECT "author"."name" AS "title" FROM "author"`,
		nil,
	)
}

// TestSelectDynamicFetchOne confirms the single-row terminal operations reuse
// the dynamic scan path.
func TestSelectDynamicFetchOne(t *testing.T) {
	resetFake()
	db := openFakeDB()
	defer db.Close()

	queueRows([]string{"total"}, []driver.Value{int64(3)})
	record, err := Select(CountStar().As("total")).From(Book).FetchOne(context.Background(), db)
	if err != nil {
		t.Fatalf("FetchOne: %v", err)
	}
	total, err := Value[int64](record, "total")
	if err != nil || total != 3 {
		t.Errorf("total = %d, %v; want 3", total, err)
	}

	queueRows([]string{"total"}, []driver.Value{int64(1)}, []driver.Value{int64(2)})
	if _, err := Select(CountStar().As("total")).From(Book).FetchOne(context.Background(), db); !errors.Is(err, ErrTooManyRows) {
		t.Errorf("FetchOne over two rows = %v, want ErrTooManyRows", err)
	}
}
