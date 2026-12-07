package gooq

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"
	"strings"
)

// Record is a dynamic row whose column count and names are established at run
// time, mirroring jOOQ's untyped org.jooq.Record. It is produced by the dynamic
// Select constructor, whose projection is assembled from a run-time field list.
// The typed Record1 through Record22 remain the preferred row types when the
// projection is known at compile time, because they preserve each column's Go
// type positionally; Record covers the projections they cannot express.
type Record struct {
	columns []string
	values  []any
}

// Size returns the number of columns in the record.
func (r Record) Size() int { return len(r.values) }

// Columns returns the projected column names in projection order. Aliased
// fields report their alias and plain columns report their column name; a
// nameless expression (for example a Raw fragment that was not aliased)
// reports the empty string. For a SELECT * projection the names come from the
// result set.
func (r Record) Columns() []string {
	out := make([]string, len(r.columns))
	copy(out, r.columns)
	return out
}

// Values returns the column values in projection order.
func (r Record) Values() []any {
	out := make([]any, len(r.values))
	copy(out, r.values)
	return out
}

// Get returns the i-th column value (zero-based), or nil when out of range,
// mirroring jOOQ's Record.get(int) with the lenient out-of-range behavior of
// the typed RecordN.Get methods.
func (r Record) Get(i int) any {
	if i < 0 || i >= len(r.values) {
		return nil
	}
	return r.values[i]
}

// GetByName returns the value of the named column, mirroring jOOQ's
// Record.get(String). The name is matched case-insensitively, consistent with
// the column matching of FetchInto; when several columns carry the name, the
// first one wins. It returns nil when no column carries the name, which is
// indistinguishable from a stored SQL NULL — callers that need to tell the two
// apart resolve the position first through Columns and use Get.
func (r Record) GetByName(name string) any {
	for i, column := range r.columns {
		if strings.EqualFold(column, name) {
			return r.values[i]
		}
	}
	return nil
}

// Field returns the value of the column named by f converted to T, inferring T
// from f (T for Field[T], sql.Null[T] for NullField[T]). It returns
// ErrNilOperand when f is nil.
func (r Record) Field[T any](f SelectField[T]) (T, error) {
	if isNilNode(f) {
		var zero T
		return zero, ErrNilOperand
	}
	return Value[T](r, f.Name())
}

// Value returns the named column of the record converted to T.
func (r Record) Value[T any](name string) (T, error) {
	return Value[T](r, name)
}

// ValueAt returns the i-th column of the record (zero-based) converted to T.
func (r Record) ValueAt[T any](i int) (T, error) {
	return ValueAt[T](r, i)
}

// Value returns the named column of the record converted to T, mirroring
// jOOQ's Record.get(String, Class). The name is matched case-insensitively. A
// SQL NULL yields the zero value of T. It returns an error when no column
// carries the name or when the stored value cannot be converted to T.
func Value[T any](r Record, name string) (T, error) {
	for i, column := range r.columns {
		if strings.EqualFold(column, name) {
			return convertRecordValue[T](r.values[i], fmt.Sprintf("%q", column))
		}
	}
	var zero T
	return zero, fmt.Errorf("gooq: column %q is not among the record's columns", name)
}

// ValueAt returns the i-th column of the record (zero-based) converted to T,
// mirroring jOOQ's Record.get(int, Class). A SQL NULL yields the zero value of
// T. It returns an error when the index is out of range or when the stored
// value cannot be converted to T.
func ValueAt[T any](r Record, i int) (T, error) {
	if i < 0 || i >= len(r.values) {
		var zero T
		return zero, fmt.Errorf("gooq: column index %d is out of range for a record of %d columns", i, len(r.values))
	}
	return convertRecordValue[T](r.values[i], fmt.Sprintf("%d", i))
}

// convertRecordValue turns a stored record value into the requested type T:
// a nil value yields the zero value of T, a directly assignable value is
// returned as is, a []byte relaxes to string (covering drivers that report
// text columns as bytes), and numeric kinds convert between one another.
// Anything else is an error rather than a silent reflect conversion, because
// reflect would, for example, turn an integer into the string of its code
// point instead of its decimal representation.
// unwrapSQLNull unwraps database/sql nullable wrappers (via driver.Valuer) so
// Value[T] and ValueAt[T] yield the inner value or zero on SQL NULL.
func unwrapSQLNull(value any) (any, bool) {
	rv := reflect.ValueOf(value)
	if !rv.IsValid() {
		return nil, true
	}
	if rv.Kind() == reflect.Pointer {
		return value, rv.IsNil()
	}
	if rv.Kind() == reflect.Struct && rv.Type().PkgPath() == "database/sql" && strings.HasPrefix(rv.Type().Name(), "Null") {
		if valuer, ok := value.(driver.Valuer); ok {
			dv, err := valuer.Value()
			if err == nil {
				return dv, dv == nil
			}
		}
	}
	return value, false
}

func convertRecordValue[T any](value any, position string) (T, error) {
	var zero T
	if value == nil {
		return zero, nil
	}
	if targetType := reflect.TypeFor[T](); targetType != nil && targetType.Kind() != reflect.Interface {
		if typed, ok := value.(T); ok {
			return typed, nil
		}
	}
	unwrapped, isNull := unwrapSQLNull(value)
	if isNull {
		return zero, nil
	}
	value = unwrapped
	if typed, ok := value.(T); ok {
		return typed, nil
	}
	if bytes, ok := value.([]byte); ok {
		if converted, ok := any(string(bytes)).(T); ok {
			return converted, nil
		}
	}
	targetType := reflect.TypeFor[T]()
	if targetType != nil && targetType.Kind() == reflect.Struct && targetType.PkgPath() == "database/sql" && strings.HasPrefix(targetType.Name(), "Null[") {
		dst := new(T)
		if wt := wrapScanTarget(dst); wt != nil {
			if err := wt.Scan(value); err == nil {
				return *dst, nil
			}
		}
		if sc, ok := any(dst).(sql.Scanner); ok {
			if err := sc.Scan(value); err == nil {
				return *dst, nil
			}
		}
	}
	if targetType != nil && isNumericKind(targetType.Kind()) {
		source := reflect.ValueOf(value)
		if isNumericKind(source.Kind()) && source.Type().ConvertibleTo(targetType) {
			return source.Convert(targetType).Interface().(T), nil
		}
	}
	return zero, fmt.Errorf("gooq: cannot use column %s value of type %T as %T", position, value, zero)
}

// isNumericKind reports whether the reflect kind is an integer or floating
// point kind, the only kinds convertRecordValue converts between.
func isNumericKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}
