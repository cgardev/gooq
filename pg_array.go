package gooq

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"
	"strings"
)

// ArrayField is a PostgreSQL typed array column or expression (such as TEXT[]
// or BIGINT[]) scanning into []T. Array expressions and operators return
// ErrArrayUnsupported when rendered for SQLite.
type ArrayField[T any] interface {
	Field[[]T]
	ArrayContains(vals ...T) Condition
	ArrayContainedBy(vals ...T) Condition
	ArrayOverlaps(vals ...T) Condition
	ArrayLength() NumericField[int64]
	Cardinality() NumericField[int64]
	Any(v T) Condition
	All(v T) Condition
	AliasAs(alias string) ArrayField[T]
}

type arrayField[T any] struct {
	field[[]T]
	elemType string
}

func pgArrayElemType[T any](override string) string {
	if override = strings.TrimSpace(override); override != "" {
		return override
	}
	t := reflect.TypeFor[T]()
	if known := postgresSQLTypeForReflect(t); known != "" {
		return known
	}
	return "TEXT"
}

type pgArrayLiteralNode[T any] struct {
	vals     []T
	elemType string
}

func (n *pgArrayLiteralNode[T]) render(b *builder) {
	if b.dialect.Name() == "sqlite" {
		b.setError(ErrArrayUnsupported)
		return
	}
	elemType := pgArrayElemType[T](n.elemType)
	if len(n.vals) == 0 {
		b.writeString("ARRAY[]::")
		b.writeString(elemType)
		b.writeString("[]")
		return
	}
	b.writeString("ARRAY[")
	for i, v := range n.vals {
		if i > 0 {
			b.writeString(", ")
		}
		b.writeString("CAST(")
		b.bind(v)
		b.writeString(" AS ")
		b.writeString(elemType)
		b.writeString(")")
	}
	b.writeString("]")
}

type pgArrayGuardNode struct {
	inner node
}

func (n *pgArrayGuardNode) render(b *builder) {
	if b.dialect.Name() == "sqlite" {
		b.setError(ErrArrayUnsupported)
		return
	}
	n.inner.render(b)
}

type pgArrayOpNode struct {
	left  node
	op    string
	right node
}

func (n *pgArrayOpNode) render(b *builder) {
	if b.dialect.Name() == "sqlite" {
		b.setError(ErrArrayUnsupported)
		return
	}
	b.writeString("(")
	n.left.render(b)
	b.writeString(" ")
	b.writeString(n.op)
	b.writeString(" ")
	n.right.render(b)
	b.writeString(")")
}

type pgArrayQuantNode struct {
	val node
	op  string
	arr node
}

func (n *pgArrayQuantNode) render(b *builder) {
	if b.dialect.Name() == "sqlite" {
		b.setError(ErrArrayUnsupported)
		return
	}
	b.writeString("(")
	n.val.render(b)
	b.writeString(" = ")
	b.writeString(n.op)
	b.writeString("(")
	n.arr.render(b)
	b.writeString("))")
}

func (a arrayField[T]) arrayValNode(v []T) node {
	if v == nil {
		return &literalNode{sql: "NULL"}
	}
	return &pgArrayLiteralNode[T]{vals: append([]T(nil), v...), elemType: a.elemType}
}

func (a arrayField[T]) bindValue(v any) node {
	if v == nil {
		return &literalNode{sql: "NULL"}
	}
	if s, ok := v.([]T); ok {
		return a.arrayValNode(s)
	}
	if ns, ok := v.(sql.Null[[]T]); ok {
		if !ns.Valid {
			return &literalNode{sql: "NULL"}
		}
		return a.arrayValNode(ns.V)
	}
	return bindOf(v)
}

func (a arrayField[T]) wrapScanDest(dst any) sql.Scanner {
	return wrapPGArrayScanTargetForce(dst)
}

func (a arrayField[T]) EQ(v []T) Condition {
	return newCondition(&pgArrayOpNode{left: a.expr, op: "=", right: a.arrayValNode(v)})
}

func (a arrayField[T]) NE(v []T) Condition {
	return newCondition(&pgArrayOpNode{left: a.expr, op: "<>", right: a.arrayValNode(v)})
}

func (a arrayField[T]) IsDistinctFrom(v []T) Condition {
	return newCondition(&pgArrayOpNode{left: a.expr, op: "IS DISTINCT FROM", right: a.arrayValNode(v)})
}

func (a arrayField[T]) IsNotDistinctFrom(v []T) Condition {
	return newCondition(&pgArrayOpNode{left: a.expr, op: "IS NOT DISTINCT FROM", right: a.arrayValNode(v)})
}

func (a arrayField[T]) In(vs ...[]T) Condition {
	nodes := make([]node, len(vs))
	for i, v := range vs {
		nodes[i] = a.arrayValNode(v)
	}
	return newCondition(&pgArrayGuardNode{inner: &inPredicate{operand: a.expr, vals: nodes}})
}

func (a arrayField[T]) NotIn(vs ...[]T) Condition {
	nodes := make([]node, len(vs))
	for i, v := range vs {
		nodes[i] = a.arrayValNode(v)
	}
	return newCondition(&pgArrayGuardNode{inner: &inPredicate{operand: a.expr, vals: nodes, negated: true}})
}

func (a arrayField[T]) Set(v []T) Assignment {
	return &assignmentNode{column: a.name, val: a.arrayValNode(v)}
}

func (a arrayField[T]) ArrayContains(vals ...T) Condition {
	return newCondition(&pgArrayOpNode{left: a.expr, op: "@>", right: &pgArrayLiteralNode[T]{vals: append([]T(nil), vals...), elemType: a.elemType}})
}

func (a arrayField[T]) ArrayContainedBy(vals ...T) Condition {
	return newCondition(&pgArrayOpNode{left: a.expr, op: "<@", right: &pgArrayLiteralNode[T]{vals: append([]T(nil), vals...), elemType: a.elemType}})
}

func (a arrayField[T]) ArrayOverlaps(vals ...T) Condition {
	return newCondition(&pgArrayOpNode{left: a.expr, op: "&&", right: &pgArrayLiteralNode[T]{vals: append([]T(nil), vals...), elemType: a.elemType}})
}

func (a arrayField[T]) ArrayLength() NumericField[int64] {
	fn := &pgArrayGuardNode{inner: &funcNode{name: "ARRAY_LENGTH", args: []node{a.expr, &literalNode{sql: "1"}}}}
	return numericField[int64]{field: field[int64]{expr: fn, name: "array_length"}}
}

func (a arrayField[T]) Cardinality() NumericField[int64] {
	fn := &pgArrayGuardNode{inner: &funcNode{name: "CARDINALITY", args: []node{a.expr}}}
	return numericField[int64]{field: field[int64]{expr: fn, name: "cardinality"}}
}

func (a arrayField[T]) Any(v T) Condition {
	return newCondition(&pgArrayQuantNode{val: bindOf(v), op: "ANY", arr: a.expr})
}

func (a arrayField[T]) All(v T) Condition {
	return newCondition(&pgArrayQuantNode{val: bindOf(v), op: "ALL", arr: a.expr})
}

func (a arrayField[T]) As(alias string) Field[[]T] {
	return a.AliasAs(alias)
}

func (a arrayField[T]) AliasAs(alias string) ArrayField[T] {
	return arrayField[T]{field: field[[]T]{expr: &aliasNode{inner: a.expr, alias: alias}, name: alias}, elemType: a.elemType}
}

// NewArrayField builds a qualified PostgreSQL array column field using the
// default PostgreSQL element type inferred from T.
func NewArrayField[T any](base TableImpl, name string) ArrayField[T] {
	return NewArrayFieldOf[T](base, name, "")
}

// NewArrayFieldOf builds a qualified PostgreSQL array column field with an
// explicit PostgreSQL element type name (such as a custom enum type like
// "book_status"), used when casting empty or typed array operands.
func NewArrayFieldOf[T any](base TableImpl, name, pgElemType string) ArrayField[T] {
	return arrayField[T]{
		field:    field[[]T]{expr: &pgArrayGuardNode{inner: newColumnNode(base, name)}, name: name},
		elemType: strings.TrimSpace(pgElemType),
	}
}

// Array constructs a PostgreSQL ARRAY[CAST($1 AS ...), ...] expression of
// element type T. On SQLite rendering returns ErrArrayUnsupported.
func Array[T any](vals ...T) ArrayField[T] {
	return ArrayOf("", vals...)
}

// ArrayOf constructs a PostgreSQL ARRAY expression using an explicit PostgreSQL
// element type name (for example "book_status").
func ArrayOf[T any](pgElemType string, vals ...T) ArrayField[T] {
	copied := append([]T(nil), vals...)
	trimmed := strings.TrimSpace(pgElemType)
	return arrayField[T]{
		field:    field[[]T]{expr: &pgArrayLiteralNode[T]{vals: copied, elemType: trimmed}, name: "array"},
		elemType: trimmed,
	}
}

// ArrayAgg returns the PostgreSQL ARRAY_AGG(f) aggregate as an
// AggregateField[[]T]. On SQLite rendering returns ErrArrayUnsupported.
func ArrayAgg[T any](f Field[T]) AggregateField[[]T] {
	if isNilNode(f) {
		return newAggregateField[[]T](&aggNode{err: ErrNilOperand}, "array_agg")
	}
	return newAggregateField[[]T](&aggNode{fn: &funcNode{name: "ARRAY_AGG", args: []node{&pgArrayGuardNode{inner: f}}}}, "array_agg")
}

// pgArrayElem represents one parsed element of a PostgreSQL text array literal.
type pgArrayElem struct {
	val    string
	isNull bool
}

func readQuotedPGArrayElem(s string, pos int) (pgArrayElem, int, error) {
	pos++ // skip opening '"'
	var buf strings.Builder
	for pos < len(s) {
		ch := s[pos]
		if ch == '\\' {
			if pos+1 >= len(s) {
				return pgArrayElem{}, pos, fmt.Errorf("gooq: unterminated escape in PostgreSQL array literal")
			}
			buf.WriteByte(s[pos+1])
			pos += 2
			continue
		}
		if ch == '"' {
			return pgArrayElem{val: buf.String()}, pos + 1, nil
		}
		buf.WriteByte(ch)
		pos++
	}
	return pgArrayElem{}, pos, fmt.Errorf("gooq: unterminated quoted element in PostgreSQL array literal")
}

func readUnquotedPGArrayElem(s string, pos int) (pgArrayElem, int, error) {
	start := pos
	for pos < len(s) && s[pos] != ',' && s[pos] != '}' {
		pos++
	}
	if start == pos {
		return pgArrayElem{}, pos, fmt.Errorf("gooq: empty unquoted element in PostgreSQL array literal")
	}
	raw := s[start:pos]
	if raw == "NULL" {
		return pgArrayElem{isNull: true}, pos, nil
	}
	return pgArrayElem{val: raw}, pos, nil
}

func parsePGArrayText(s string) ([]pgArrayElem, error) {
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		return nil, fmt.Errorf("gooq: invalid PostgreSQL array literal %q", s)
	}
	if len(s) == 2 {
		return []pgArrayElem{}, nil
	}
	var out []pgArrayElem
	pos := 1
	end := len(s) - 1
	for {
		var elem pgArrayElem
		var err error
		if s[pos] == '"' {
			elem, pos, err = readQuotedPGArrayElem(s, pos)
		} else {
			elem, pos, err = readUnquotedPGArrayElem(s, pos)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, elem)
		if pos == end {
			return out, nil
		}
		if s[pos] != ',' {
			return nil, fmt.Errorf("gooq: unexpected character %q in PostgreSQL array literal", s[pos])
		}
		pos++
		if pos >= end {
			return nil, fmt.Errorf("gooq: trailing comma in PostgreSQL array literal")
		}
	}
}

var sqlScannerType = reflect.TypeFor[sql.Scanner]()

func isPGArraySliceType(t reflect.Type, allowBytes bool) bool {
	if t.Kind() != reflect.Slice {
		return false
	}
	// Never hijack named slice types that implement sql.Scanner themselves.
	if reflect.PointerTo(t).Implements(sqlScannerType) {
		return false
	}
	if !allowBytes && t.Elem().Kind() == reflect.Uint8 {
		return false
	}
	return true
}

func isNullSliceStruct(t reflect.Type, allowBytes bool) (reflect.Type, bool) {
	if t.Kind() != reflect.Struct || t.PkgPath() != "database/sql" || !strings.HasPrefix(t.Name(), "Null[") {
		return nil, false
	}
	vField, ok := t.FieldByName("V")
	if !ok || !isPGArraySliceType(vField.Type, allowBytes) {
		return nil, false
	}
	return vField.Type, true
}

func wrapPGArrayScanTarget(dst any) sql.Scanner {
	return wrapPGArrayScanTargetMode(dst, false)
}

func wrapPGArrayScanTargetForce(dst any) sql.Scanner {
	return wrapPGArrayScanTargetMode(dst, true)
}

func wrapPGArrayScanTargetMode(dst any, allowBytes bool) sql.Scanner {
	rv := reflect.ValueOf(dst)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		return nil
	}
	elem := rv.Elem().Type()
	if sliceType, ok := isNullSliceStruct(elem, allowBytes); ok {
		return &pgArrayScanTarget{dst: rv.Elem(), sliceType: sliceType, isNullWrapper: true}
	}
	if _, ok := dst.(sql.Scanner); ok {
		return nil
	}
	if isPGArraySliceType(elem, allowBytes) {
		return &pgArrayScanTarget{dst: rv.Elem(), sliceType: elem}
	}
	return nil
}

type pgArrayScanTarget struct {
	dst           reflect.Value
	sliceType     reflect.Type
	isNullWrapper bool
}

func (p *pgArrayScanTarget) Scan(src any) error {
	if src == nil {
		p.dst.Set(reflect.Zero(p.dst.Type()))
		return nil
	}
	var text string
	switch v := src.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return fmt.Errorf("gooq: cannot scan %T into PostgreSQL array %s", src, p.sliceType)
	}
	elems, err := parsePGArrayText(text)
	if err != nil {
		return err
	}
	sliceVal := reflect.MakeSlice(p.sliceType, len(elems), len(elems))
	for i, e := range elems {
		if err := assignPGArrayElem(sliceVal.Index(i).Addr().Interface(), e); err != nil {
			return err
		}
	}
	if p.isNullWrapper {
		p.dst.FieldByName("V").Set(sliceVal)
		p.dst.FieldByName("Valid").SetBool(true)
		return nil
	}
	p.dst.Set(sliceVal)
	return nil
}

func assignPGArrayElem(dst any, e pgArrayElem) error {
	if e.isNull {
		return sql.ConvertAssign(driver.ScanContext{}, dst, nil)
	}
	if wt := wrapScanTarget(dst); wt != nil {
		return wt.Scan(e.val)
	}
	return sql.ConvertAssign(driver.ScanContext{}, dst, e.val)
}
