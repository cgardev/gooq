package gooq

import (
	"context"
	"database/sql"
	"iter"
)

func fetchRows[R any](ctx context.Context, db Querier, q Statement, scan func(*sql.Rows) (R, error)) ([]R, error) {
	query, args, err := renderForQuerier(db, q)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []R
	for rows.Next() {
		r, err := scan(rows)
		if err != nil {
			return nil, TranslateError(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, TranslateError(err)
	}
	if err := rows.Close(); err != nil {
		return nil, TranslateError(err)
	}
	return out, nil
}

func fetchAtMostOneRows[R any](ctx context.Context, db Querier, q Statement, scan func(*sql.Rows) (R, error)) (R, bool, error) {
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
		if err := rows.Err(); err != nil {
			return zero, false, TranslateError(err)
		}
		if err := rows.Close(); err != nil {
			return zero, false, TranslateError(err)
		}
		return zero, false, nil
	}
	first, err := scan(rows)
	if err != nil {
		return zero, false, TranslateError(err)
	}
	if rows.Next() {
		return zero, false, ErrTooManyRows
	}
	if err := rows.Err(); err != nil {
		return zero, false, TranslateError(err)
	}
	if err := rows.Close(); err != nil {
		return zero, false, TranslateError(err)
	}
	return first, true, nil
}

// ReturningStep is the terminal step of an INSERT, UPDATE, or DELETE statement
// with a RETURNING clause. It satisfies Statement and exposes both Execute and
// the full fluent fetch surface over the returned row type R.
type ReturningStep[R any] struct {
	stmt            node
	dialect         Dialect
	dialectExplicit bool
	scan            func(*sql.Rows) (R, error)
}

func (r ReturningStep[R]) render(b *builder) {
	if isNilNode(r.stmt) {
		b.setError(ErrNilOperand)
		return
	}
	r.stmt.render(b)
}

// Using selects the dialect used by SQL, Execute, and fetch methods.
func (r ReturningStep[R]) Using(d Dialect) ReturningStep[R] {
	cp := r
	cp.dialect = d
	cp.dialectExplicit = d != nil
	return cp
}

// SQL renders the statement using the bound dialect.
func (r ReturningStep[R]) SQL() (string, []any, error) {
	return r.SQLFor(r.dialect)
}

func (r ReturningStep[R]) boundDialect() Dialect   { return r.dialect }
func (r ReturningStep[R]) isDialectExplicit() bool { return r.dialectExplicit }

func (r ReturningStep[R]) projectionFields() []node {
	if p, ok := r.stmt.(projectionFieldsProvider); ok {
		return p.projectionFields()
	}
	return nil
}

// SQLFor renders the statement using an explicit dialect.
func (r ReturningStep[R]) SQLFor(d Dialect) (string, []any, error) {
	b := newBuilder(d)
	r.render(b)
	return b.result()
}

func (r ReturningStep[R]) sqlForQuerier(q Querier) (string, []any, error) {
	d, m := resolveDialectAndMapping(q, r.dialect, r.dialectExplicit)
	b := newBuilderWithMapping(d, m)
	r.render(b)
	return b.result()
}

// Execute runs the statement via ExecContext, discarding returned rows.
func (r ReturningStep[R]) Execute(ctx context.Context, db Querier) (sql.Result, error) {
	query, args, err := r.sqlForQuerier(db)
	if err != nil {
		return nil, err
	}
	return db.ExecContext(ctx, query, args...)
}

// Fetch executes the RETURNING statement and returns every returned row as R.
func (r ReturningStep[R]) Fetch(ctx context.Context, db Querier) ([]R, error) {
	return fetchRows(ctx, db, r, r.scan)
}

// FetchOne returns the single returned row, the zero value when none is
// returned, or ErrTooManyRows when more than one row is returned.
func (r ReturningStep[R]) FetchOne(ctx context.Context, db Querier) (R, error) {
	row, _, err := fetchAtMostOneRows(ctx, db, r, r.scan)
	return row, err
}

// FetchSingle returns the single returned row, sql.ErrNoRows when none is
// returned, or ErrTooManyRows when more than one row is returned.
func (r ReturningStep[R]) FetchSingle(ctx context.Context, db Querier) (R, error) {
	row, ok, err := fetchAtMostOneRows(ctx, db, r, r.scan)
	if err != nil {
		return row, err
	}
	if !ok {
		return row, sql.ErrNoRows
	}
	return row, nil
}

// FetchOptional returns the single returned row and true, the zero value and
// false when none is returned, or ErrTooManyRows when more than one is returned.
func (r ReturningStep[R]) FetchOptional(ctx context.Context, db Querier) (R, bool, error) {
	return fetchAtMostOneRows(ctx, db, r, r.scan)
}

// FetchAny returns the first returned row and true, or the zero value and false
// when no row is returned.
func (r ReturningStep[R]) FetchAny(ctx context.Context, db Querier) (R, bool, error) {
	return fetchAnyRows(ctx, db, r, r.scan)
}

// FetchSeq streams returned rows lazily using iter.Seq2.
func (r ReturningStep[R]) FetchSeq(ctx context.Context, db Querier) iter.Seq2[R, error] {
	return fetchSeqRows(ctx, db, r, r.scan)
}

// FetchInto executes the RETURNING statement and maps every row into struct S.
func (r ReturningStep[R]) FetchInto[S any](ctx context.Context, db Querier) ([]S, error) {
	return FetchInto[S](ctx, db, r)
}

// FetchOneInto executes the RETURNING statement and maps the single row into S.
func (r ReturningStep[R]) FetchOneInto[S any](ctx context.Context, db Querier) (S, error) {
	return FetchOneInto[S](ctx, db, r)
}

// FetchSingleInto executes the RETURNING statement and maps the single row into
// S, returning sql.ErrNoRows when none is returned.
func (r ReturningStep[R]) FetchSingleInto[S any](ctx context.Context, db Querier) (S, error) {
	return fetchSingleInto[S](ctx, db, r)
}

// FetchOptionalInto executes the RETURNING statement and returns the single
// mapped row and true, or zero and false when none is returned.
func (r ReturningStep[R]) FetchOptionalInto[S any](ctx context.Context, db Querier) (S, bool, error) {
	return fetchAtMostOneInto[S](ctx, db, r)
}

// FetchAnyInto executes the RETURNING statement and returns the first mapped
// row and true, or zero and false when none is returned.
func (r ReturningStep[R]) FetchAnyInto[S any](ctx context.Context, db Querier) (S, bool, error) {
	return fetchAnyInto[S](ctx, db, r)
}

// FetchSeqInto streams returned rows mapped into S lazily using iter.Seq2.
func (r ReturningStep[R]) FetchSeqInto[S any](ctx context.Context, db Querier) iter.Seq2[S, error] {
	return fetchSeqInto[S](ctx, db, r)
}

// FetchMap executes the RETURNING statement, maps each row into S, and indexes
// results by keyColumn converted to K.
func (r ReturningStep[R]) FetchMap[K comparable, S any](ctx context.Context, db Querier, keyColumn string) (map[K]S, error) {
	return FetchMap[K, S](ctx, db, r, keyColumn)
}

// FetchMapBy executes the RETURNING statement, maps each row into S, and
// indexes results using keyFn.
func (r ReturningStep[R]) FetchMapBy[S any, K comparable](ctx context.Context, db Querier, keyFn func(S) K) (map[K]S, error) {
	return fetchMapBy(ctx, db, r, keyFn)
}

// FetchGroups executes the RETURNING statement, maps each row into S, and
// groups results by keyColumn converted to K.
func (r ReturningStep[R]) FetchGroups[K comparable, S any](ctx context.Context, db Querier, keyColumn string) (map[K][]S, error) {
	return FetchGroups[K, S](ctx, db, r, keyColumn)
}

// FetchGroupsBy executes the RETURNING statement, maps each row into S, and
// groups results using keyFn.
func (r ReturningStep[R]) FetchGroupsBy[S any, K comparable](ctx context.Context, db Querier, keyFn func(S) K) (map[K][]S, error) {
	return fetchGroupsBy(ctx, db, r, keyFn)
}

// FetchAs executes the RETURNING statement and transforms each row R via mapFn.
func (r ReturningStep[R]) FetchAs[U any](ctx context.Context, db Querier, mapFn func(R) U) ([]U, error) {
	return fetchAsRows(r.FetchSeq(ctx, db), mapFn)
}

type returningAttach func(cols []AnyField) (node, Dialect, bool)

func makeReturningDynamic(attach returningAttach, cols []AnyField) ReturningStep[Record] {
	stmt, d, explicit := attach(cols)
	return ReturningStep[Record]{
		stmt:            stmt,
		dialect:         d,
		dialectExplicit: explicit,
		scan:            recordScannerForFields(cols),
	}
}

func makeReturning1[T1 any](attach returningAttach, f1 SelectField[T1]) ReturningStep[Record1[T1]] {
	stmt, d, explicit := attach([]AnyField{f1})
	nodes := []node{f1}
	return ReturningStep[Record1[T1]]{
		stmt:            stmt,
		dialect:         d,
		dialectExplicit: explicit,
		scan: func(rows *sql.Rows) (Record1[T1], error) {
			var r Record1[T1]
			err := scanRowForFields(rows, nodes, &r.V1)
			return r, err
		},
	}
}

func makeReturning2[T1, T2 any](attach returningAttach, f1 SelectField[T1], f2 SelectField[T2]) ReturningStep[Record2[T1, T2]] {
	stmt, d, explicit := attach([]AnyField{f1, f2})
	nodes := []node{f1, f2}
	return ReturningStep[Record2[T1, T2]]{
		stmt:            stmt,
		dialect:         d,
		dialectExplicit: explicit,
		scan: func(rows *sql.Rows) (Record2[T1, T2], error) {
			var r Record2[T1, T2]
			err := scanRowForFields(rows, nodes, &r.V1, &r.V2)
			return r, err
		},
	}
}

func makeReturning3[T1, T2, T3 any](attach returningAttach, f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3]) ReturningStep[Record3[T1, T2, T3]] {
	stmt, d, explicit := attach([]AnyField{f1, f2, f3})
	nodes := []node{f1, f2, f3}
	return ReturningStep[Record3[T1, T2, T3]]{
		stmt:            stmt,
		dialect:         d,
		dialectExplicit: explicit,
		scan: func(rows *sql.Rows) (Record3[T1, T2, T3], error) {
			var r Record3[T1, T2, T3]
			err := scanRowForFields(rows, nodes, &r.V1, &r.V2, &r.V3)
			return r, err
		},
	}
}

func makeReturning4[T1, T2, T3, T4 any](attach returningAttach, f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4]) ReturningStep[Record4[T1, T2, T3, T4]] {
	stmt, d, explicit := attach([]AnyField{f1, f2, f3, f4})
	nodes := []node{f1, f2, f3, f4}
	return ReturningStep[Record4[T1, T2, T3, T4]]{
		stmt:            stmt,
		dialect:         d,
		dialectExplicit: explicit,
		scan: func(rows *sql.Rows) (Record4[T1, T2, T3, T4], error) {
			var r Record4[T1, T2, T3, T4]
			err := scanRowForFields(rows, nodes, &r.V1, &r.V2, &r.V3, &r.V4)
			return r, err
		},
	}
}

func makeReturning5[T1, T2, T3, T4, T5 any](attach returningAttach, f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5]) ReturningStep[Record5[T1, T2, T3, T4, T5]] {
	stmt, d, explicit := attach([]AnyField{f1, f2, f3, f4, f5})
	nodes := []node{f1, f2, f3, f4, f5}
	return ReturningStep[Record5[T1, T2, T3, T4, T5]]{
		stmt:            stmt,
		dialect:         d,
		dialectExplicit: explicit,
		scan: func(rows *sql.Rows) (Record5[T1, T2, T3, T4, T5], error) {
			var r Record5[T1, T2, T3, T4, T5]
			err := scanRowForFields(rows, nodes, &r.V1, &r.V2, &r.V3, &r.V4, &r.V5)
			return r, err
		},
	}
}

func makeReturning6[T1, T2, T3, T4, T5, T6 any](attach returningAttach, f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5], f6 SelectField[T6]) ReturningStep[Record6[T1, T2, T3, T4, T5, T6]] {
	stmt, d, explicit := attach([]AnyField{f1, f2, f3, f4, f5, f6})
	nodes := []node{f1, f2, f3, f4, f5, f6}
	return ReturningStep[Record6[T1, T2, T3, T4, T5, T6]]{
		stmt:            stmt,
		dialect:         d,
		dialectExplicit: explicit,
		scan: func(rows *sql.Rows) (Record6[T1, T2, T3, T4, T5, T6], error) {
			var r Record6[T1, T2, T3, T4, T5, T6]
			err := scanRowForFields(rows, nodes, &r.V1, &r.V2, &r.V3, &r.V4, &r.V5, &r.V6)
			return r, err
		},
	}
}
