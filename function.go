package gooq

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"reflect"
	"strings"
	"time"
)

var driverValuerType = reflect.TypeFor[driver.Valuer]()

// This file holds the SQL function and expression catalog: a generic function
// node and node-local constructors for aggregates, conditional and null-handling
// expressions, a CASE builder, a CAST, and a small string and math catalog. Each
// construct is a self-rendering node that delegates only genuinely
// dialect-specific fragments to the active Dialect, and every public constructor
// returns a typed Field so the results compose with the rest of the builder.

// funcNode renders a generic SQL function call: "NAME(" followed by the
// comma-separated arguments and a closing parenthesis. When distinct is set, the
// argument list is prefixed with "DISTINCT ", which backs aggregates such as
// COUNT(DISTINCT column).
type funcNode struct {
	name     string
	args     []node
	distinct bool
	orderBy  []node
}

func (f *funcNode) clone() *funcNode {
	if f == nil {
		return &funcNode{}
	}
	cp := *f
	cp.args = append([]node(nil), f.args...)
	cp.orderBy = append([]node(nil), f.orderBy...)
	return &cp
}

func (f *funcNode) render(b *builder) {
	b.writeString(f.name)
	b.writeString("(")
	if f.distinct {
		b.writeString("DISTINCT ")
	}
	renderList(b, f.args)
	if len(f.orderBy) > 0 {
		b.writeString(" ORDER BY ")
		renderList(b, f.orderBy)
	}
	b.writeString(")")
}

// starNode renders an unqualified "*", used as the argument to COUNT(*) and
// anywhere a wildcard projection is required.
type starNode struct{}

func (starNode) render(b *builder) { b.writeString("*") }

// Star returns a field rendering an unqualified "*". It is type-erased because a
// wildcard has no single column type; use it as the argument to Function or in a
// projection where the element type does not matter.
func Star() AnyField {
	return field[any]{expr: starNode{}, name: "*"}
}

// Function builds a typed call to an arbitrary SQL function whose arguments are
// fields or expressions. The result type T is chosen by the caller, mirroring
// jOOQ's DSL.function. Each argument renders as its own column or expression
// rather than binding a value.
func Function[T any](name string, args ...AnyField) Field[T] {
	nodes := make([]node, len(args))
	for i, a := range args {
		nodes[i] = a
	}
	return field[T]{expr: &funcNode{name: name, args: nodes}, name: name}
}

// Count returns the COUNT of the given field's non-null values as an
// AggregateField[int64] supporting FilterWhere and Over.
func Count(f AnyField) AggregateField[int64] {
	if isNilNode(f) {
		return newAggregateField[int64](&aggNode{err: ErrNilOperand}, "count")
	}
	return newAggregateField[int64](&aggNode{fn: &funcNode{name: "COUNT", args: []node{f}}}, "count")
}

// CountStar returns COUNT(*), counting every row regardless of nulls, as an
// AggregateField[int64] supporting FilterWhere and Over.
func CountStar() AggregateField[int64] {
	return newAggregateField[int64](&aggNode{fn: &funcNode{name: "COUNT", args: []node{starNode{}}}}, "count")
}

// CountDistinct returns COUNT(DISTINCT field), counting the distinct non-null
// values of the field, as an AggregateField[int64].
func CountDistinct(f AnyField) AggregateField[int64] {
	if isNilNode(f) {
		return newAggregateField[int64](&aggNode{err: ErrNilOperand}, "count")
	}
	return newAggregateField[int64](&aggNode{fn: &funcNode{name: "COUNT", args: []node{f}, distinct: true}}, "count")
}

// Sum returns the SUM aggregate of the given field, preserving the field's type
// as an AggregateField[T] supporting FilterWhere and Over.
func Sum[T any](f Field[T]) AggregateField[T] {
	if isNilNode(f) {
		return newAggregateField[T](&aggNode{err: ErrNilOperand}, "sum")
	}
	return newAggregateField[T](&aggNode{fn: &funcNode{name: "SUM", args: []node{f}}}, "sum")
}

// Avg returns the AVG aggregate of the given field as an AggregateField[float64]
// supporting FilterWhere and Over.
func Avg[T any](f Field[T]) AggregateField[float64] {
	if isNilNode(f) {
		return newAggregateField[float64](&aggNode{err: ErrNilOperand}, "avg")
	}
	return newAggregateField[float64](&aggNode{fn: &funcNode{name: "AVG", args: []node{f}}}, "avg")
}

// Min returns the MIN aggregate of the given field, preserving the field's type
// as an AggregateField[T] supporting FilterWhere and Over.
func Min[T any](f Field[T]) AggregateField[T] {
	if isNilNode(f) {
		return newAggregateField[T](&aggNode{err: ErrNilOperand}, "min")
	}
	return newAggregateField[T](&aggNode{fn: &funcNode{name: "MIN", args: []node{f}}}, "min")
}

// Max returns the MAX aggregate of the given field, preserving the field's type
// as an AggregateField[T] supporting FilterWhere and Over.
func Max[T any](f Field[T]) AggregateField[T] {
	if isNilNode(f) {
		return newAggregateField[T](&aggNode{err: ErrNilOperand}, "max")
	}
	return newAggregateField[T](&aggNode{fn: &funcNode{name: "MAX", args: []node{f}}}, "max")
}

// Coalesce returns the first non-null operand, rendered as COALESCE(a, b, ...).
// The first operand is a typed field; the remaining operands may be values
// (which bind) or fields and expressions (which render as identifiers), exactly
// like the field-operand operator variants elsewhere in the builder.
func Coalesce[T any](first Field[T], rest ...any) Field[T] {
	args := make([]node, 0, len(rest)+1)
	args = append(args, first)
	for _, r := range rest {
		args = append(args, exprOf(r))
	}
	return field[T]{expr: &funcNode{name: "COALESCE", args: args}, name: "coalesce"}
}

// NullIf returns NULLIF(a, b): the SQL NULL when the two operands are equal and
// the first operand otherwise. The comparison value binds as an argument.
func NullIf[T any](a Field[T], b T) Field[T] {
	return field[T]{expr: &funcNode{name: "NULLIF", args: []node{a, bindOf(b)}}, name: "nullif"}
}

type greatestLeastNode struct {
	pgName     string
	sqliteName string
	args       []node
}

func (g *greatestLeastNode) render(b *builder) {
	if b.dialect.Name() == "sqlite" {
		if len(g.args) == 1 {
			// Single-argument MAX/MIN on SQLite is an aggregate rather than a
			// scalar function; render the single operand directly.
			b.writeString("(")
			g.args[0].render(b)
			b.writeString(")")
			return
		}
		b.writeString(g.sqliteName)
	} else {
		b.writeString(g.pgName)
	}
	b.writeString("(")
	renderList(b, g.args)
	b.writeString(")")
}

// Greatest returns the greatest of its operands, rendered as GREATEST(a, b, ...)
// on PostgreSQL (ignoring NULLs unless all arguments are NULL) and as SQLite's
// native multi-argument scalar MAX(a, b, ...) on SQLite (which returns NULL if
// any argument is NULL). A single-argument call renders as a scalar expression.
func Greatest[T any](first Field[T], rest ...any) Field[T] {
	args := make([]node, 0, len(rest)+1)
	args = append(args, first)
	for _, r := range rest {
		args = append(args, exprOf(r))
	}
	return field[T]{expr: &greatestLeastNode{pgName: "GREATEST", sqliteName: "MAX", args: args}, name: "greatest"}
}

// Least returns the least of its operands, rendered as LEAST(a, b, ...) on
// PostgreSQL (ignoring NULLs unless all arguments are NULL) and as SQLite's
// native multi-argument scalar MIN(a, b, ...) on SQLite (which returns NULL if
// any argument is NULL). A single-argument call renders as a scalar expression.
func Least[T any](first Field[T], rest ...any) Field[T] {
	args := make([]node, 0, len(rest)+1)
	args = append(args, first)
	for _, r := range rest {
		args = append(args, exprOf(r))
	}
	return field[T]{expr: &greatestLeastNode{pgName: "LEAST", sqliteName: "MIN", args: args}, name: "least"}
}

// caseWhen is one WHEN/THEN branch of a CASE expression.
type caseWhen struct {
	cond node
	then node
}

// caseNode renders a searched CASE expression: a sequence of WHEN/THEN branches
// followed by an optional ELSE and a terminating END.
type caseNode struct {
	subject     node
	whens       []caseWhen
	hasElse     bool
	elseVal     node
	pgParamType string
}

func (c *caseNode) clone() *caseNode {
	if c == nil {
		return &caseNode{}
	}
	cp := *c
	cp.whens = append([]caseWhen(nil), c.whens...)
	return &cp
}

func postgresKnownSQLType(t reflect.Type) string {
	switch t {
	case reflect.TypeFor[time.Time](), reflect.TypeFor[sql.NullTime]():
		return "TIMESTAMPTZ"
	case reflect.TypeFor[json.RawMessage]():
		return "JSONB"
	case reflect.TypeFor[sql.NullInt64]():
		return "BIGINT"
	case reflect.TypeFor[sql.NullInt32]():
		return "INTEGER"
	case reflect.TypeFor[sql.NullInt16](), reflect.TypeFor[sql.NullByte]():
		return "SMALLINT"
	case reflect.TypeFor[sql.NullFloat64]():
		return "DOUBLE PRECISION"
	case reflect.TypeFor[sql.NullBool]():
		return "BOOLEAN"
	default:
		return ""
	}
}

func postgresKindSQLType(t reflect.Type) string {
	if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 && t.PkgPath() == "" {
		return "BYTEA"
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int64, reflect.Uint, reflect.Uint64, reflect.Uint32:
		return "BIGINT"
	case reflect.Int32, reflect.Uint16:
		return "INTEGER"
	case reflect.Int16, reflect.Int8, reflect.Uint8:
		return "SMALLINT"
	case reflect.Float32:
		return "REAL"
	case reflect.Float64:
		return "DOUBLE PRECISION"
	case reflect.Bool:
		return "BOOLEAN"
	default:
		return ""
	}
}

func postgresSQLTypeForReflect(t reflect.Type) string {
	if t == nil {
		return ""
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if known := postgresKnownSQLType(t); known != "" {
		return known
	}
	if t.Kind() == reflect.Struct && t.PkgPath() == "database/sql" && strings.HasPrefix(t.Name(), "Null[") {
		if f, ok := t.FieldByName("V"); ok {
			return postgresSQLTypeForReflect(f.Type)
		}
	}
	if t.Implements(driverValuerType) || reflect.PointerTo(t).Implements(driverValuerType) {
		return ""
	}
	return postgresKindSQLType(t)
}

func isUntypedCaseBranch(n node) bool {
	if u, ok := n.(interface{ unwrapExpr() node }); ok {
		n = u.unwrapExpr()
	}
	if _, ok := n.(*bindParam); ok {
		return true
	}
	if l, ok := n.(*literalNode); ok {
		return strings.EqualFold(strings.TrimSpace(l.sql), "NULL")
	}
	if r, ok := n.(*rawValueNode); ok && len(r.args) == 0 {
		return strings.EqualFold(strings.TrimSpace(r.sql), "NULL")
	}
	return false
}

func (c *caseNode) allBranchesUntyped() bool {
	for _, w := range c.whens {
		if !isUntypedCaseBranch(w.then) {
			return false
		}
	}
	return !c.hasElse || isUntypedCaseBranch(c.elseVal)
}

func renderCaseBranch(b *builder, n node, castType string) {
	if isNilNode(n) {
		b.setError(ErrNilOperand)
		return
	}
	if _, isBind := n.(*bindParam); castType != "" && isBind {
		b.writeString("CAST(")
		n.render(b)
		b.writeString(" AS ")
		b.writeString(castType)
		b.writeString(")")
		return
	}
	n.render(b)
}

func (c *caseNode) render(b *builder) {
	if len(c.whens) == 0 {
		b.setError(ErrNilOperand)
		return
	}
	castType := ""
	if b.dialect.Name() == "postgres" && c.pgParamType != "" {
		widening := c.pgParamType == "BIGINT" || c.pgParamType == "INTEGER" || c.pgParamType == "DOUBLE PRECISION"
		if c.allBranchesUntyped() || widening {
			castType = c.pgParamType
		}
	}
	b.writeString("CASE")
	if c.subject != nil {
		b.writeString(" ")
		c.subject.render(b)
	}
	for _, w := range c.whens {
		if isNilNode(w.cond) {
			b.setError(ErrNilOperand)
			return
		}
		b.writeString(" WHEN ")
		w.cond.render(b)
		b.writeString(" THEN ")
		renderCaseBranch(b, w.then, castType)
	}
	if c.hasElse {
		b.writeString(" ELSE ")
		renderCaseBranch(b, c.elseVal, castType)
	}
	b.writeString(" END")
}

// CaseBuilder accumulates the branches of a searched CASE expression using
// copy-on-write cloning so branching a CASE never mutates earlier variants.
type CaseBuilder[T any] struct {
	node *caseNode
}

// Case begins a searched CASE expression producing values of type T.
func Case[T any]() CaseBuilder[T] {
	return CaseBuilder[T]{node: &caseNode{pgParamType: postgresSQLTypeForReflect(reflect.TypeFor[T]())}}
}

// When adds a "WHEN condition THEN value" branch whose result value binds as an
// argument.
func (c CaseBuilder[T]) When(cond Condition, then T) CaseBuilder[T] {
	cp := c.node.clone()
	cp.whens = append(cp.whens, caseWhen{cond: cond, then: bindOf(then)})
	return CaseBuilder[T]{node: cp}
}

// WhenField adds a "WHEN condition THEN field" branch whose result renders as the
// given field's column or expression rather than binding a value.
func (c CaseBuilder[T]) WhenField(cond Condition, then Field[T]) CaseBuilder[T] {
	cp := c.node.clone()
	cp.whens = append(cp.whens, caseWhen{cond: cond, then: then})
	return CaseBuilder[T]{node: cp}
}

// Else sets the ELSE result of the CASE expression, binding its value as an
// argument. Calling Else more than once replaces the previous ELSE value.
func (c CaseBuilder[T]) Else(v T) CaseBuilder[T] {
	cp := c.node.clone()
	cp.hasElse = true
	cp.elseVal = bindOf(v)
	return CaseBuilder[T]{node: cp}
}

// ElseField sets the ELSE result of the CASE expression to another typed field
// or expression rather than binding a value.
func (c CaseBuilder[T]) ElseField(f Field[T]) CaseBuilder[T] {
	cp := c.node.clone()
	cp.hasElse = true
	cp.elseVal = f
	return CaseBuilder[T]{node: cp}
}

// End finalises the CASE expression and returns it as a typed Field[T].
func (c CaseBuilder[T]) End() Field[T] {
	return field[T]{expr: c.node.clone(), name: "case"}
}

// castNode renders "CAST(expr AS sqltype)". The target type is verbatim SQL, so
// the caller chooses a spelling valid for the active dialect.
type castNode struct {
	inner   node
	sqlType string
}

func (c *castNode) render(b *builder) {
	b.writeString("CAST(")
	c.inner.render(b)
	b.writeString(" AS ")
	b.writeString(c.sqlType)
	b.writeString(")")
}

// Cast converts the given field or expression to the named SQL type, rendered as
// CAST(expr AS sqltype), and returns it as a Field[T]. The SQL type is spliced
// verbatim, so the caller supplies a spelling valid for the target dialect.
func Cast[T any](f AnyField, sqlType string) Field[T] {
	return field[T]{expr: &castNode{inner: f, sqlType: strings.TrimSpace(sqlType)}, name: "cast"}
}

// Upper returns UPPER(field) as a covariant StringField.
func Upper(f Field[string]) StringField {
	return stringField{field: field[string]{expr: &funcNode{name: "UPPER", args: []node{f}}, name: "upper"}}
}

// Lower returns LOWER(field) as a covariant StringField.
func Lower(f Field[string]) StringField {
	return stringField{field: field[string]{expr: &funcNode{name: "LOWER", args: []node{f}}, name: "lower"}}
}

// Length returns LENGTH(field) as a covariant NumericField[int64].
func Length(f Field[string]) NumericField[int64] {
	return numericField[int64]{field: field[int64]{expr: &funcNode{name: "LENGTH", args: []node{f}}, name: "length"}}
}

// Trim returns TRIM(field) as a covariant StringField.
func Trim(f Field[string]) StringField {
	return stringField{field: field[string]{expr: &funcNode{name: "TRIM", args: []node{f}}, name: "trim"}}
}

// Abs returns ABS(field) as a covariant NumericField[T].
func Abs[T any](f Field[T]) NumericField[T] {
	return numericField[T]{field: field[T]{expr: &funcNode{name: "ABS", args: []node{f}}, name: "abs"}}
}

// Round returns ROUND(field) as a covariant NumericField[T].
func Round[T any](f Field[T]) NumericField[T] {
	return numericField[T]{field: field[T]{expr: &funcNode{name: "ROUND", args: []node{f}}, name: "round"}}
}
