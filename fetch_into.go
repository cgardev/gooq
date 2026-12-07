package gooq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"iter"
	"math"
	"reflect"
	"strings"
)

// FetchInto runs the supplied statement and maps every result row into a new
// value of the struct type S, returning the resulting slice.
//
// Columns are matched to struct fields by the `db` struct tag; a field tagged
// `db:"col"` receives the value of the result column named "col". When a field
// has no db tag, its Go field name is matched case-insensitively against the
// column name. Result columns without a matching exported struct field are
// skipped. Pointer fields and types implementing the standard library
// sql.Scanner interface are supported, as are values implementing
// driver.Valuer. The error returned by rows.Err is propagated.
func FetchInto[S any](ctx context.Context, db Querier, q Statement) ([]S, error) {
	if isNilNode(q) {
		return nil, ErrNilOperand
	}
	query, args, err := renderForQuerier(db, q)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	mapper, err := newRowMapperForStmt[S](rows, q)
	if err != nil {
		return nil, err
	}

	var out []S
	for rows.Next() {
		row, err := mapper.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, TranslateError(err)
	}
	if err := rows.Close(); err != nil {
		return nil, TranslateError(err)
	}
	return out, nil
}

// FetchOneInto runs the statement and returns a single mapped row. It returns
// the zero value of S and a nil error when no row matches, the single row when
// exactly one matches, or ErrTooManyRows when more than one row matches. It
// stops reading after the second row rather than buffering the entire result.
func FetchOneInto[S any](ctx context.Context, db Querier, q Statement) (S, error) {
	row, _, err := fetchAtMostOneInto[S](ctx, db, q)
	return row, err
}

func fetchAtMostOneInto[S any](ctx context.Context, db Querier, q Statement) (S, bool, error) {
	var zero S
	if isNilNode(q) {
		return zero, false, ErrNilOperand
	}
	query, args, err := renderForQuerier(db, q)
	if err != nil {
		return zero, false, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return zero, false, err
	}
	defer rows.Close()

	mapper, err := newRowMapperForStmt[S](rows, q)
	if err != nil {
		return zero, false, err
	}
	if !rows.Next() {
		return zero, false, TranslateError(rows.Err())
	}
	first, err := mapper.scan(rows)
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

func fetchSingleInto[S any](ctx context.Context, db Querier, q Statement) (S, error) {
	row, ok, err := fetchAtMostOneInto[S](ctx, db, q)
	if err != nil {
		return row, err
	}
	if !ok {
		return row, sql.ErrNoRows
	}
	return row, nil
}

func fetchAnyInto[S any](ctx context.Context, db Querier, q Statement) (S, bool, error) {
	var zero S
	if isNilNode(q) {
		return zero, false, ErrNilOperand
	}
	query, args, err := renderForQuerier(db, q)
	if err != nil {
		return zero, false, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return zero, false, err
	}
	defer rows.Close()

	mapper, err := newRowMapperForStmt[S](rows, q)
	if err != nil {
		return zero, false, err
	}
	if !rows.Next() {
		return zero, false, TranslateError(rows.Err())
	}
	first, err := mapper.scan(rows)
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

func fetchSeqInto[S any](ctx context.Context, db Querier, q Statement) iter.Seq2[S, error] {
	return func(yield func(S, error) bool) {
		var zero S
		if isNilNode(q) {
			yield(zero, ErrNilOperand)
			return
		}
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

		mapper, err := newRowMapperForStmt[S](rows, q)
		if err != nil {
			yield(zero, err)
			return
		}
		for rows.Next() {
			row, err := mapper.scan(rows)
			if err != nil {
				yield(zero, err)
				return
			}
			if !yield(row, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(zero, TranslateError(err))
		}
	}
}

func fetchMapBy[S any, K comparable](ctx context.Context, db Querier, q Statement, keyFn func(S) K) (map[K]S, error) {
	if keyFn == nil {
		return nil, ErrNilOperand
	}
	out := map[K]S{}
	for row, err := range fetchSeqInto[S](ctx, db, q) {
		if err != nil {
			return nil, err
		}
		key := keyFn(row)
		if err := checkKeyHashable(key); err != nil {
			return nil, err
		}
		out[key] = row
	}
	return out, nil
}

func fetchGroupsBy[S any, K comparable](ctx context.Context, db Querier, q Statement, keyFn func(S) K) (map[K][]S, error) {
	if keyFn == nil {
		return nil, ErrNilOperand
	}
	out := map[K][]S{}
	for row, err := range fetchSeqInto[S](ctx, db, q) {
		if err != nil {
			return nil, err
		}
		key := keyFn(row)
		if err := checkKeyHashable(key); err != nil {
			return nil, err
		}
		out[key] = append(out[key], row)
	}
	return out, nil
}

// FetchMap runs the statement, maps each row into a value of S, and indexes the
// results by the value of keyColumn cast to K. The keyColumn must name one of
// the columns selected by the statement. When two rows share a key, the later
// row overwrites the earlier one.
func FetchMap[K comparable, S any](ctx context.Context, db Querier, q Statement, keyColumn string) (map[K]S, error) {
	out := map[K]S{}
	err := fetchKeyed[K, S](ctx, db, q, keyColumn, func(key K, row S) {
		out[key] = row
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// FetchGroups runs the statement, maps each row into a value of S, and groups
// the results by the value of keyColumn cast to K. The keyColumn must name one
// of the columns selected by the statement. Rows that share a key are appended
// to the same slice in result order.
func FetchGroups[K comparable, S any](ctx context.Context, db Querier, q Statement, keyColumn string) (map[K][]S, error) {
	out := map[K][]S{}
	err := fetchKeyed[K, S](ctx, db, q, keyColumn, func(key K, row S) {
		out[key] = append(out[key], row)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// fetchKeyed runs the statement and, for every row, maps it into a value of S
// and extracts the key column as K, invoking collect with the pair. It backs
// both FetchMap and FetchGroups.
func fetchKeyed[K comparable, S any](ctx context.Context, db Querier, q Statement, keyColumn string, collect func(K, S)) error {
	if isNilNode(q) {
		return ErrNilOperand
	}
	query, args, err := renderForQuerier(db, q)
	if err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	mapper, err := newRowMapperForStmt[S](rows, q)
	if err != nil {
		return err
	}
	keyIndex, err := mapper.columnIndex(keyColumn)
	if err != nil {
		return err
	}

	for rows.Next() {
		row, raw, err := mapper.scanWithRaw(rows)
		if err != nil {
			return err
		}
		key, err := convertKey[K](raw[keyIndex])
		if err != nil {
			return err
		}
		collect(key, row)
	}
	if err := rows.Err(); err != nil {
		return TranslateError(err)
	}
	return TranslateError(rows.Close())
}

// rowMapper holds the precomputed plan for mapping a result set into the struct
// type S. The plan is derived once from the column list and reused for every
// row of the same result set.
type rowMapper[S any] struct {
	structType reflect.Type
	columns    []string
	// targets[i] is the struct field index path for result column i, or nil when
	// no struct field matches the column and it must be discarded.
	targets [][]int
	// projFields holds the projected AST nodes when the statement supplies a
	// positional projection matching len(columns), so ConvertedField and
	// ArrayField scanners apply during FetchInto as well.
	projFields []node
}

func newRowMapperForStmt[S any](rows *sql.Rows, q Statement) (*rowMapper[S], error) {
	m, err := newRowMapper[S](rows)
	if err != nil {
		return nil, err
	}
	if p, ok := q.(projectionFieldsProvider); ok {
		if fields := p.projectionFields(); len(fields) == len(m.columns) {
			m.projFields = fields
		}
	}
	return m, nil
}

// newRowMapper inspects the result set columns and the struct type S to build a
// reusable mapping plan. It returns an error when S is not a struct type.
func newRowMapper[S any](rows *sql.Rows) (*rowMapper[S], error) {
	var zero S
	structType := reflect.TypeOf(zero)
	if structType == nil || structType.Kind() != reflect.Struct {
		return nil, fmt.Errorf("gooq: FetchInto target %T is not a struct type", zero)
	}

	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	fieldByColumn := buildFieldIndex(structType)
	targets := make([][]int, len(columns))
	for i, column := range columns {
		if index, ok := fieldByColumn[strings.ToLower(column)]; ok {
			targets[i] = index
		}
	}

	return &rowMapper[S]{
		structType: structType,
		columns:    columns,
		targets:    targets,
	}, nil
}

// buildFieldIndex maps a lower-cased lookup key to the field index path for
// every exported field of the struct. A field tagged `db:"col"` is registered
// under "col"; fields without a tag are registered under their lower-cased Go
// field name. The db tag takes precedence so an explicit mapping is never
// shadowed by a field-name fallback.
func buildFieldIndex(structType reflect.Type) map[string][]int {
	tagged := map[string][]int{}
	byName := map[string][]int{}
	for i := 0; i < structType.NumField(); i++ {
		field := structType.Field(i)
		if field.PkgPath != "" {
			// Unexported fields cannot be addressed for scanning.
			continue
		}
		tag, hasTag := field.Tag.Lookup("db")
		if hasTag {
			tag = strings.TrimSpace(strings.Split(tag, ",")[0])
		}
		if hasTag && tag == "-" {
			continue
		}
		if hasTag && tag != "" {
			tagged[strings.ToLower(tag)] = field.Index
			continue
		}
		byName[strings.ToLower(field.Name)] = field.Index
	}
	// Tagged entries win over field-name fallbacks for the same key.
	for key, index := range tagged {
		byName[key] = index
	}
	return byName
}

// columnIndex returns the unique result-set position of the named column,
// matched case-insensitively, or ErrAmbiguousKeyColumn when multiple columns
// share that name.
func (m *rowMapper[S]) columnIndex(column string) (int, error) {
	target := strings.ToLower(column)
	found := -1
	for i, name := range m.columns {
		if strings.ToLower(name) != target {
			continue
		}
		if found >= 0 {
			return 0, fmt.Errorf("%w: %q", ErrAmbiguousKeyColumn, column)
		}
		found = i
	}
	if found < 0 {
		return 0, fmt.Errorf("gooq: key column %q is not among the selected columns", column)
	}
	return found, nil
}

// scan maps the current row into a new value of S.
func (m *rowMapper[S]) scan(rows *sql.Rows) (S, error) {
	row, _, err := m.scanWithRaw(rows)
	return row, err
}

// scanWithRaw maps the current row into a new value of S and also returns the
// raw scan targets for every column. The raw slice lets keyed fetches read a
// key column even when it is also mapped into a struct field. Columns that map
// to a struct field are scanned directly into the field's address; unmapped
// columns are scanned into a discarded placeholder.
func (m *rowMapper[S]) scanWithRaw(rows *sql.Rows) (S, []any, error) {
	var result S
	structValue := reflect.ValueOf(&result).Elem()

	targets := make([]any, len(m.columns))
	raw := make([]any, len(m.columns))
	for i, index := range m.targets {
		if index == nil {
			placeholder := new(any)
			targets[i] = placeholder
			raw[i] = placeholder
			continue
		}
		fieldAddr := structValue.FieldByIndex(index).Addr().Interface()
		targets[i] = fieldAddr
		raw[i] = fieldAddr
	}

	var scanFields []node
	if len(m.projFields) == len(m.columns) {
		scanFields = make([]node, len(m.columns))
		for i, index := range m.targets {
			if index != nil {
				scanFields[i] = m.projFields[i]
			}
		}
	}
	if err := scanRowForFields(rows, scanFields, targets...); err != nil {
		return result, nil, err
	}
	return result, raw, nil
}

func keyAllowsNull(t reflect.Type) bool {
	if t == nil || t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface {
		return true
	}
	return t.Kind() == reflect.Struct && t.PkgPath() == "database/sql" && strings.HasPrefix(t.Name(), "Null")
}

func isHashableValue(rv reflect.Value) bool {
	if !rv.IsValid() {
		return true
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Map, reflect.Func:
		return false
	case reflect.Float32, reflect.Float64:
		return !math.IsNaN(rv.Float())
	case reflect.Complex64, reflect.Complex128:
		c := rv.Complex()
		return !math.IsNaN(real(c)) && !math.IsNaN(imag(c))
	case reflect.Interface:
		return rv.IsNil() || isHashableValue(rv.Elem())
	case reflect.Struct:
		return rv.Type().Comparable() && structIsHashable(rv)
	case reflect.Array:
		return rv.Type().Comparable() && arrayIsHashable(rv)
	default:
		return rv.Type().Comparable()
	}
}

func structIsHashable(rv reflect.Value) bool {
	for i := 0; i < rv.NumField(); i++ {
		if !isHashableValue(rv.Field(i)) {
			return false
		}
	}
	return true
}

func arrayIsHashable(rv reflect.Value) bool {
	for i := 0; i < rv.Len(); i++ {
		if !isHashableValue(rv.Index(i)) {
			return false
		}
	}
	return true
}

func checkKeyHashable(v any) error {
	if !isHashableValue(reflect.ValueOf(v)) {
		return fmt.Errorf("%w: %T", ErrUnhashableKey, v)
	}
	return nil
}

// convertKey turns a scanned key value into the requested key type K, rejecting
// SQL NULL for non-nullable key types and NaN / unhashable runtime values.
func convertKey[K comparable](scanned any) (K, error) {
	var zero K
	keyType := reflect.TypeFor[K]()
	value := dereference(scanned)

	if value == nil {
		if !keyAllowsNull(keyType) {
			return zero, fmt.Errorf("%w: %s", ErrNullKey, keyType)
		}
		return zero, nil
	}
	if typed, ok := value.(K); ok {
		if err := checkKeyHashable(typed); err != nil {
			return zero, err
		}
		return typed, nil
	}
	source := reflect.ValueOf(value)
	if keyType != nil && source.Type().ConvertibleTo(keyType) {
		typed := source.Convert(keyType).Interface().(K)
		if err := checkKeyHashable(typed); err != nil {
			return zero, err
		}
		return typed, nil
	}
	return zero, fmt.Errorf("gooq: cannot use key value of type %T as key type %T", value, zero)
}

// dereference unwraps a scan target back to the underlying scanned value. A
// *any placeholder yields its element, any other pointer is followed once, and
// a driver.Valuer is resolved to its driver value so it can be compared.
func dereference(scanned any) any {
	switch v := scanned.(type) {
	case *any:
		return *v
	case nil:
		return nil
	}

	rv := reflect.ValueOf(scanned)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil
		}
		elem := rv.Elem().Interface()
		if valuer, ok := elem.(driver.Valuer); ok {
			if dv, err := valuer.Value(); err == nil {
				return dv
			}
		}
		return elem
	}
	return scanned
}
