package gooq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"
)

func TestScanFlexibleTimestamp(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		raw     any
		want    time.Time
		wantErr bool
	}{
		{"rfc3339", "2024-01-02T03:04:05Z", time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), false},
		{"sqlite datetime", "2024-01-02 03:04:05", time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), false},
		{"sqlite date", "2024-01-02", time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC), false},
		{"go time string UTC", "2024-01-02 03:04:05 +0000 UTC", time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), false},
		{"go time string monotonic", "2024-01-02 03:04:05.123456 +0000 UTC m=+0.001234", time.Date(2024, 1, 2, 3, 4, 5, 123456000, time.UTC), false},
		{"go time string named zone", "2024-06-15 10:20:30 +0545 Nepal", time.Date(2024, 6, 15, 10, 20, 30, 0, time.FixedZone("", 20700)), false},
		{"go time string m=local zone", "2024-06-15 10:20:30 +0545 m=local", time.Date(2024, 6, 15, 10, 20, 30, 0, time.FixedZone("", 20700)), false},
		{"bytes timestamp", []byte("2024-01-02 03:04:05"), time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), false},
		{"malformed m=garbage", "2024-01-02 m=garbage", time.Time{}, true},
		{"malformed monotonic", "2024-01-02 03:04:05 +0000 UTC m=bad", time.Time{}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFake()
			db := openFakeDB()
			defer db.Close()
			queueRows([]string{"ts"}, []driver.Value{tc.raw})

			rec, err := Select1(Book.CreatedAt).From(Book).FetchSingle(ctx, db)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected scan error for %v, got %v", tc.raw, rec.V1)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !rec.V1.Equal(tc.want) {
				t.Fatalf("got %v, want %v", rec.V1, tc.want)
			}
		})
	}
}

func TestScanFlexibleRawMessage(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		raw  any
		want string
		nilV bool
	}{
		{"text object", `{"a":1}`, `{"a":1}`, false},
		{"bytes object", []byte(`{"b":2}`), `{"b":2}`, false},
		{"int64 scalar", int64(42), `42`, false},
		{"float64 scalar", 1.25, `1.25`, false},
		{"bool scalar", true, `true`, false},
		{"sql null", nil, ``, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFake()
			db := openFakeDB()
			defer db.Close()
			queueRows([]string{"attributes"}, []driver.Value{tc.raw})

			rec, err := Select1(Book.Attributes).From(Book).FetchSingle(ctx, db)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.nilV {
				if rec.V1 != nil {
					t.Fatalf("got %q, want nil", string(rec.V1))
				}
				return
			}
			if string(rec.V1) != tc.want {
				t.Fatalf("got %q, want %q", string(rec.V1), tc.want)
			}
		})
	}
}

func TestDetachRawBytesAndFetchOptional(t *testing.T) {
	ctx := context.Background()

	t.Run("detaches sql.RawBytes across rows", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		buf1 := []byte("row1")
		buf2 := []byte("row2")
		queueRows([]string{"b", "nb"}, []driver.Value{buf1, buf2})

		type rawRow struct {
			B  sql.RawBytes            `db:"b"`
			NB *sql.Null[sql.RawBytes] `db:"nb"`
		}
		rows, err := FetchInto[rawRow](ctx, db, Select1(Book.Title).From(Book))
		if err != nil {
			t.Fatalf("FetchInto: %v", err)
		}
		buf1[0] = 'X'
		buf2[0] = 'Y'
		if string(rows[0].B) != "row1" || rows[0].NB == nil || string(rows[0].NB.V) != "row2" {
			t.Fatalf("RawBytes mutated: B=%q NB=%+v", string(rows[0].B), rows[0].NB)
		}
	})

	t.Run("FetchOptional handles 0, 1, and >1 rows", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		queueRows([]string{"id"})
		_, ok, err := Select1(Author.ID).From(Author).FetchOptional(ctx, db)
		if err != nil || ok {
			t.Fatalf("0 rows: ok=%v err=%v", ok, err)
		}

		queueRows([]string{"id"}, []driver.Value{int64(7)})
		rec, ok, err := Select1(Author.ID).From(Author).FetchOptional(ctx, db)
		if err != nil || !ok || rec.V1 != 7 {
			t.Fatalf("1 row: rec=%+v ok=%v err=%v", rec, ok, err)
		}

		queueRows([]string{"id"}, []driver.Value{int64(1)}, []driver.Value{int64(2)})
		_, _, err = Select1(Author.ID).From(Author).FetchOptional(ctx, db)
		if !errors.Is(err, ErrTooManyRows) {
			t.Fatalf(">1 rows: err=%v, want ErrTooManyRows", err)
		}
	})
}

func TestFetchMapKeyValidationAndRecordNullUnwrap(t *testing.T) {
	ctx := context.Background()
	type item struct {
		ID int64 `db:"id"`
	}

	t.Run("rejects NULL key for non-nullable key type", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()
		queueRows([]string{"k", "id"}, []driver.Value{nil, int64(1)})

		_, err := FetchMap[int64, item](ctx, db, Select1(Author.ID).From(Author), "k")
		if !errors.Is(err, ErrNullKey) {
			t.Fatalf("err = %v, want ErrNullKey", err)
		}
	})

	t.Run("rejects NaN float key", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()
		queueRows([]string{"k", "id"}, []driver.Value{math.NaN(), int64(1)})

		_, err := FetchMap[float64, item](ctx, db, Select1(Author.ID).From(Author), "k")
		if !errors.Is(err, ErrUnhashableKey) {
			t.Fatalf("err = %v, want ErrUnhashableKey", err)
		}
	})

	t.Run("rejects duplicate key column name", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()
		queueRows([]string{"id", "id"}, []driver.Value{int64(1), int64(2)})

		_, err := FetchMap[int64, item](ctx, db, Select1(Author.ID).From(Author), "id")
		if !errors.Is(err, ErrAmbiguousKeyColumn) {
			t.Fatalf("err = %v, want ErrAmbiguousKeyColumn", err)
		}
	})

	t.Run("converts byte slice key to string and rejects unhashable struct key", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()
		queueRows([]string{"k", "id"}, []driver.Value{[]byte("ab"), int64(1)})

		m, err := FetchMap[string, item](ctx, db, Select1(Author.ID).From(Author), "k")
		if err != nil || m["ab"].ID != 1 {
			t.Fatalf("byte->string FetchMap = %+v, %v", m, err)
		}

		type dynKey struct{ V any }
		if err := checkKeyHashable(dynKey{V: []byte("ab")}); !errors.Is(err, ErrUnhashableKey) {
			t.Fatalf("dynKey with []byte err = %v, want ErrUnhashableKey", err)
		}
	})

	t.Run("Record Value unwraps sql.Null wrappers", func(t *testing.T) {
		rec := Record{
			columns: []string{"valid_str", "null_str", "raw_null"},
			values: []any{
				sql.Null[string]{V: "Ada", Valid: true},
				sql.Null[string]{Valid: false},
				sql.NullString{Valid: false},
			},
		}
		got, err := Value[string](rec, "valid_str")
		if err != nil || got != "Ada" {
			t.Fatalf("valid_str = %q, %v", got, err)
		}
		gotNull, err := Value[string](rec, "null_str")
		if err != nil || gotNull != "" {
			t.Fatalf("null_str = %q, %v", gotNull, err)
		}
		gotAny, err := Value[any](rec, "raw_null")
		if err != nil || gotAny != nil {
			t.Fatalf("raw_null as any = %#v, %v", gotAny, err)
		}
		gotWrapper, err := Value[sql.Null[string]](rec, "valid_str")
		if err != nil || !gotWrapper.Valid || gotWrapper.V != "Ada" {
			t.Fatalf("wrapper = %+v, %v", gotWrapper, err)
		}
	})

	t.Run("nullable json.RawMessage target in struct", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()
		queueRows([]string{"j"}, []driver.Value{nil})
		type row struct {
			J sql.Null[json.RawMessage] `db:"j"`
		}
		got, err := FetchOneInto[row](ctx, db, Select1(Book.Attributes).From(Book))
		if err != nil || got.J.Valid {
			t.Fatalf("got=%+v err=%v", got, err)
		}
	})
}
