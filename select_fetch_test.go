package gooq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"math"
	"testing"
)

func TestFluentGenericFetchMethods(t *testing.T) {
	type bookDTO struct {
		ID    int64   `db:"id"`
		Title string  `db:"title"`
		Price float64 `db:"price"`
	}

	ctx := context.Background()
	q := Select3(Book.ID, Book.Title, Book.Price).From(Book).Where(Book.Price.GT(0))

	t.Run("FetchInto promoted on SelectConditionStep", func(t *testing.T) {
		resetFake()
		queueRows(
			[]string{"id", "title", "price"},
			[]driver.Value{int64(1), "Dune", float64(1500)},
			[]driver.Value{int64(2), "Foundation", float64(1200)},
		)
		db := openFakeDB()
		defer db.Close()

		got, err := q.FetchInto[bookDTO](ctx, db)
		if err != nil {
			t.Fatalf("FetchInto error: %v", err)
		}
		if len(got) != 2 || got[0].Title != "Dune" || got[1].Price != 1200 {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("FetchSingleInto and FetchOptionalInto", func(t *testing.T) {
		resetFake()
		queueRows([]string{"id", "title", "price"})
		db := openFakeDB()
		defer db.Close()

		if _, err := q.FetchSingleInto[bookDTO](ctx, db); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("empty FetchSingleInto err = %v, want sql.ErrNoRows", err)
		}

		queueRows([]string{"id", "title", "price"}, []driver.Value{int64(7), "Go 1.27", float64(2500)})
		got, ok, err := q.FetchOptionalInto[bookDTO](ctx, db)
		if err != nil || !ok || got.ID != 7 {
			t.Fatalf("FetchOptionalInto = (%+v, %v, %v)", got, ok, err)
		}

		queueRows([]string{"id", "title", "price"}, []driver.Value{int64(7), "Go 1.27", float64(2500)})
		single, err := q.FetchSingleInto[bookDTO](ctx, db)
		if err != nil || single.Title != "Go 1.27" {
			t.Fatalf("FetchSingleInto = (%+v, %v)", single, err)
		}

		queueRows(
			[]string{"id", "title", "price"},
			[]driver.Value{int64(1), "A", float64(10)},
			[]driver.Value{int64(2), "B", float64(20)},
		)
		if _, err := q.FetchOneInto[bookDTO](ctx, db); !errors.Is(err, ErrTooManyRows) {
			t.Fatalf("multi FetchOneInto err = %v, want ErrTooManyRows", err)
		}
	})

	t.Run("FetchAny and FetchAnyInto stop at first row", func(t *testing.T) {
		resetFake()
		queueRows(
			[]string{"id", "title", "price"},
			[]driver.Value{int64(10), "First", float64(100)},
			[]driver.Value{int64(20), "Second", float64(200)},
		)
		db := openFakeDB()
		defer db.Close()

		r, ok, err := q.FetchAny(ctx, db)
		if err != nil || !ok || r.V1 != 10 || r.V2 != "First" {
			t.Fatalf("FetchAny = (%+v, %v, %v)", r, ok, err)
		}

		queueRows(
			[]string{"id", "title", "price"},
			[]driver.Value{int64(11), "FirstDTO", float64(110)},
			[]driver.Value{int64(22), "SecondDTO", float64(220)},
		)
		dto, ok, err := q.FetchAnyInto[bookDTO](ctx, db)
		if err != nil || !ok || dto.ID != 11 {
			t.Fatalf("FetchAnyInto = (%+v, %v, %v)", dto, ok, err)
		}

		queueRows([]string{"id", "title", "price"})
		if _, ok, err := q.FetchAny(ctx, db); err != nil || ok {
			t.Fatalf("empty FetchAny = (ok=%v, err=%v)", ok, err)
		}
		queueRows([]string{"id", "title", "price"})
		if _, ok, err := q.FetchAnyInto[bookDTO](ctx, db); err != nil || ok {
			t.Fatalf("empty FetchAnyInto = (ok=%v, err=%v)", ok, err)
		}
	})

	t.Run("FetchMapBy, FetchGroupsBy, FetchMap, FetchGroups, FetchAs", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		seed := func() {
			queueRows(
				[]string{"id", "title", "price"},
				[]driver.Value{int64(1), "A", float64(100)},
				[]driver.Value{int64(2), "B", float64(100)},
				[]driver.Value{int64(3), "C", float64(200)},
			)
		}

		seed()
		byID, err := q.FetchMapBy(ctx, db, func(b bookDTO) int64 { return b.ID })
		if err != nil || len(byID) != 3 || byID[2].Title != "B" {
			t.Fatalf("FetchMapBy = (%+v, %v)", byID, err)
		}

		seed()
		byPrice, err := q.FetchGroupsBy(ctx, db, func(b bookDTO) float64 { return b.Price })
		if err != nil || len(byPrice[100]) != 2 || len(byPrice[200]) != 1 {
			t.Fatalf("FetchGroupsBy = (%+v, %v)", byPrice, err)
		}

		seed()
		m, err := q.FetchMap[int64, bookDTO](ctx, db, "id")
		if err != nil || len(m) != 3 {
			t.Fatalf("FetchMap = (%+v, %v)", m, err)
		}

		seed()
		g, err := q.FetchGroups[float64, bookDTO](ctx, db, "price")
		if err != nil || len(g[100]) != 2 {
			t.Fatalf("FetchGroups = (%+v, %v)", g, err)
		}

		seed()
		titles, err := q.FetchAs(ctx, db, func(r Record3[int64, string, float64]) string { return r.V2 })
		if err != nil || len(titles) != 3 || titles[0] != "A" || titles[2] != "C" {
			t.Fatalf("FetchAs = (%+v, %v)", titles, err)
		}

		if _, err := q.FetchMapBy[bookDTO, int64](ctx, db, nil); !errors.Is(err, ErrNilOperand) {
			t.Errorf("FetchMapBy(nil) err = %v, want ErrNilOperand", err)
		}
		if _, err := q.FetchGroupsBy[bookDTO, int64](ctx, db, nil); !errors.Is(err, ErrNilOperand) {
			t.Errorf("FetchGroupsBy(nil) err = %v, want ErrNilOperand", err)
		}
		if _, err := q.FetchAs[string](ctx, db, nil); !errors.Is(err, ErrNilOperand) {
			t.Errorf("FetchAs(nil) err = %v, want ErrNilOperand", err)
		}

		seed()
		if _, err := q.FetchMapBy(ctx, db, func(bookDTO) float64 { return math.NaN() }); !errors.Is(err, ErrUnhashableKey) {
			t.Errorf("FetchMapBy(NaN) err = %v, want ErrUnhashableKey", err)
		}
		seed()
		if _, err := q.FetchMapBy(ctx, db, func(bookDTO) any { return [0][]int{} }); !errors.Is(err, ErrUnhashableKey) {
			t.Errorf("FetchMapBy([0][]int) err = %v, want ErrUnhashableKey", err)
		}
		seed()
		if _, err := q.FetchGroupsBy(ctx, db, func(bookDTO) float64 { return math.NaN() }); !errors.Is(err, ErrUnhashableKey) {
			t.Errorf("FetchGroupsBy(NaN) err = %v, want ErrUnhashableKey", err)
		}
	})

	t.Run("FetchSeq and FetchSeqInto support early break and error propagation", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		queueRows(
			[]string{"id", "title", "price"},
			[]driver.Value{int64(1), "One", float64(10)},
			[]driver.Value{int64(2), "Two", float64(20)},
			[]driver.Value{int64(3), "Three", float64(30)},
		)
		var seen []int64
		for r, err := range q.FetchSeq(ctx, db) {
			if err != nil {
				t.Fatalf("FetchSeq err: %v", err)
			}
			seen = append(seen, r.V1)
			if len(seen) == 2 {
				break
			}
		}
		if len(seen) != 2 || seen[0] != 1 || seen[1] != 2 {
			t.Fatalf("FetchSeq seen = %v, want [1 2]", seen)
		}

		queueRows(
			[]string{"id", "title", "price"},
			[]driver.Value{int64(10), "Alpha", float64(100)},
			[]driver.Value{int64(20), "Beta", float64(200)},
		)
		var dtos []bookDTO
		for row, err := range q.FetchSeqInto[bookDTO](ctx, db) {
			if err != nil {
				t.Fatalf("FetchSeqInto err: %v", err)
			}
			dtos = append(dtos, row)
			break
		}
		if len(dtos) != 1 || dtos[0].Title != "Alpha" {
			t.Fatalf("FetchSeqInto dtos = %+v", dtos)
		}

		var zero SelectFinalStep[Record1[int64]]
		var gotErr error
		for _, err := range zero.FetchSeq(ctx, db) {
			gotErr = err
		}
		if !errors.Is(gotErr, ErrNilOperand) {
			t.Errorf("zero.FetchSeq err = %v, want ErrNilOperand", gotErr)
		}
		gotErr = nil
		for _, err := range zero.FetchSeqInto[bookDTO](ctx, db) {
			gotErr = err
		}
		if !errors.Is(gotErr, ErrNilOperand) {
			t.Errorf("zero.FetchSeqInto err = %v, want ErrNilOperand", gotErr)
		}
	})

	t.Run("FetchExists and FetchCount render wrapped SQL", func(t *testing.T) {
		resetFake()
		db := openFakeDB()
		defer db.Close()

		queueRows([]string{"exists"}, []driver.Value{true})
		ok, err := q.FetchExists(ctx, db)
		if err != nil || !ok {
			t.Fatalf("FetchExists = (%v, %v)", ok, err)
		}
		wantExists := `SELECT EXISTS (SELECT "book"."id", "book"."title", "book"."price" FROM "book" WHERE "book"."price" > $1)`
		if gotSQL, _ := lastQuery(); gotSQL != wantExists {
			t.Errorf("FetchExists query = %q, want %q", gotSQL, wantExists)
		}

		queueRows([]string{"count"}, []driver.Value{int64(42)})
		n, err := q.FetchCount(ctx, db)
		if err != nil || n != 42 {
			t.Fatalf("FetchCount = (%d, %v)", n, err)
		}
		wantCount := `SELECT COUNT(*) FROM (SELECT "book"."id", "book"."title", "book"."price" FROM "book" WHERE "book"."price" > $1) AS "_gooq_count"`
		if gotSQL, _ := lastQuery(); gotSQL != wantCount {
			t.Errorf("FetchCount query = %q, want %q", gotSQL, wantCount)
		}

		var zero SelectFinalStep[Record1[int64]]
		if _, err := zero.FetchExists(ctx, db); !errors.Is(err, ErrNilOperand) {
			t.Errorf("zero.FetchExists err = %v, want ErrNilOperand", err)
		}
		if _, err := zero.FetchCount(ctx, db); !errors.Is(err, ErrNilOperand) {
			t.Errorf("zero.FetchCount err = %v, want ErrNilOperand", err)
		}
	})
}
