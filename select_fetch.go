package gooq

import (
	"context"
	"database/sql"
	"iter"
)

func fetchAnyRows[R any](ctx context.Context, db Querier, q Statement, scan func(*sql.Rows) (R, error)) (R, bool, error) {
	var zero R
	query, args, err := renderForQuerier(db, q)
	if err != nil {
		return zero, false, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return zero, false, err
	}
	defer rows.Close()

	if !rows.Next() {
		return zero, false, TranslateError(rows.Err())
	}
	first, err := scan(rows)
	if err != nil {
		return zero, false, TranslateError(err)
	}
	if err := rows.Close(); err != nil {
		return zero, false, TranslateError(err)
	}
	if err := rows.Err(); err != nil {
		return zero, false, TranslateError(err)
	}
	return first, true, nil
}

func fetchSeqRows[R any](ctx context.Context, db Querier, q Statement, scan func(*sql.Rows) (R, error)) iter.Seq2[R, error] {
	return func(yield func(R, error) bool) {
		var zero R
		query, args, err := renderForQuerier(db, q)
		if err != nil {
			yield(zero, err)
			return
		}
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			yield(zero, err)
			return
		}
		defer rows.Close()

		for rows.Next() {
			r, err := scan(rows)
			if err != nil {
				yield(zero, err)
				return
			}
			if !yield(r, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(zero, TranslateError(err))
		}
	}
}

func fetchAsRows[R, U any](seq iter.Seq2[R, error], mapFn func(R) U) ([]U, error) {
	if mapFn == nil {
		return nil, ErrNilOperand
	}
	var out []U
	for r, err := range seq {
		if err != nil {
			return nil, err
		}
		out = append(out, mapFn(r))
	}
	return out, nil
}

// FetchAny returns the first matching row and true, or the zero value and false
// when no row matches. Unlike FetchOptional, it does not fail when multiple rows
// match.
func (s SelectFinalStep[R]) FetchAny(ctx context.Context, db Querier) (R, bool, error) {
	b := s.builder()
	return fetchAnyRows(ctx, db, s, b.scan)
}

// FetchSeq streams matching rows lazily using a Go range-over-func iterator.
// Breaking out of the loop closes the underlying *sql.Rows immediately.
func (s SelectFinalStep[R]) FetchSeq(ctx context.Context, db Querier) iter.Seq2[R, error] {
	b := s.builder()
	return fetchSeqRows(ctx, db, s, b.scan)
}

// FetchExists executes SELECT EXISTS (<query>) and reports whether the query
// matches at least one row.
func (s SelectFinalStep[R]) FetchExists(ctx context.Context, db Querier) (bool, error) {
	b := s.builder()
	d, m := resolveDialectAndMapping(db, b.dialect, b.dialectExplicit)
	bld := newBuilderWithMapping(d, m)
	bld.writeString("SELECT ")
	Exists(s).render(bld)
	query, args, err := bld.result()
	if err != nil {
		return false, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return false, rows.Err()
	}
	var exists bool
	if err := scanRow(rows, &exists); err != nil {
		return false, err
	}
	return exists, rows.Err()
}

// FetchCount executes SELECT COUNT(*) FROM (<query>) AS "_gooq_count" and
// returns the total number of rows produced by the query.
func (s SelectFinalStep[R]) FetchCount(ctx context.Context, db Querier) (int64, error) {
	b := s.builder()
	d, m := resolveDialectAndMapping(db, b.dialect, b.dialectExplicit)
	bld := newBuilderWithMapping(d, m)
	bld.writeString("SELECT COUNT(*) FROM ")
	s.renderSubquery(bld)
	bld.writeString(" AS ")
	bld.writeIdentifier("_gooq_count")
	query, args, err := bld.result()
	if err != nil {
		return 0, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	if !rows.Next() {
		return 0, rows.Err()
	}
	var count int64
	if err := scanRow(rows, &count); err != nil {
		return 0, err
	}
	return count, rows.Err()
}

// FetchInto executes the query and maps every row into a struct of type S.
func (s SelectFinalStep[R]) FetchInto[S any](ctx context.Context, db Querier) ([]S, error) {
	return FetchInto[S](ctx, db, s)
}

// FetchOneInto executes the query and maps the single row into S, returning the
// zero value when no row matches or ErrTooManyRows when more than one matches.
func (s SelectFinalStep[R]) FetchOneInto[S any](ctx context.Context, db Querier) (S, error) {
	return FetchOneInto[S](ctx, db, s)
}

// FetchSingleInto executes the query and maps the single row into S, returning
// sql.ErrNoRows when none matches or ErrTooManyRows when more than one matches.
func (s SelectFinalStep[R]) FetchSingleInto[S any](ctx context.Context, db Querier) (S, error) {
	return fetchSingleInto[S](ctx, db, s)
}

// FetchOptionalInto executes the query and returns the mapped single row and
// true, the zero value and false when none matches, or ErrTooManyRows when more
// than one matches.
func (s SelectFinalStep[R]) FetchOptionalInto[S any](ctx context.Context, db Querier) (S, bool, error) {
	return fetchAtMostOneInto[S](ctx, db, s)
}

// FetchAnyInto executes the query and returns the first mapped row and true, or
// the zero value and false when no row matches.
func (s SelectFinalStep[R]) FetchAnyInto[S any](ctx context.Context, db Querier) (S, bool, error) {
	return fetchAnyInto[S](ctx, db, s)
}

// FetchMap executes the query, maps each row into S, and indexes results by
// keyColumn converted to K.
func (s SelectFinalStep[R]) FetchMap[K comparable, S any](ctx context.Context, db Querier, keyColumn string) (map[K]S, error) {
	return FetchMap[K, S](ctx, db, s, keyColumn)
}

// FetchMapBy executes the query, maps each row into S, and indexes results
// using the typed key extractor keyFn.
func (s SelectFinalStep[R]) FetchMapBy[S any, K comparable](ctx context.Context, db Querier, keyFn func(S) K) (map[K]S, error) {
	return fetchMapBy(ctx, db, s, keyFn)
}

// FetchGroups executes the query, maps each row into S, and groups results by
// keyColumn converted to K.
func (s SelectFinalStep[R]) FetchGroups[K comparable, S any](ctx context.Context, db Querier, keyColumn string) (map[K][]S, error) {
	return FetchGroups[K, S](ctx, db, s, keyColumn)
}

// FetchGroupsBy executes the query, maps each row into S, and groups results
// using the typed key extractor keyFn.
func (s SelectFinalStep[R]) FetchGroupsBy[S any, K comparable](ctx context.Context, db Querier, keyFn func(S) K) (map[K][]S, error) {
	return fetchGroupsBy(ctx, db, s, keyFn)
}

// FetchAs executes the query and transforms each typed row R into U via mapFn.
func (s SelectFinalStep[R]) FetchAs[U any](ctx context.Context, db Querier, mapFn func(R) U) ([]U, error) {
	return fetchAsRows(s.FetchSeq(ctx, db), mapFn)
}

// FetchSeqInto streams mapped structs of type S lazily using iter.Seq2.
func (s SelectFinalStep[R]) FetchSeqInto[S any](ctx context.Context, db Querier) iter.Seq2[S, error] {
	return fetchSeqInto[S](ctx, db, s)
}
