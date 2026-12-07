package gooq

import "database/sql"

// AnyField is a type-erased field usable where the element type does not matter:
// projection column lists, GROUP BY, INSERT column lists, and RETURNING.
type AnyField interface {
	node
	// Name returns the unqualified column or expression name.
	Name() string
}

// SelectField is a projected SQL column or expression whose scanned Go type is
// ScanT. Both Field[T] (scanning into T) and NullField[T] (scanning into
// sql.Null[T]) implement SelectField, allowing Select1..22, Returning1..6,
// Columns1..8, and Record.Field to infer ScanT directly.
type SelectField[ScanT any] interface {
	AnyField
	selectFieldScanType(ScanT)
}

// Field is a typed column or expression. Comparison methods take a value of the
// field's own type T, so the compiler rejects mismatched comparisons. Field is
// the Go counterpart of jOOQ's Field<T>.
type Field[T any] interface {
	SelectField[T]

	// Comparisons against a value of the field's type.
	EQ(v T) Condition
	NE(v T) Condition
	GT(v T) Condition
	LT(v T) Condition
	GE(v T) Condition
	LE(v T) Condition

	// Set membership, nullability, and range.
	In(vs ...T) Condition
	NotIn(vs ...T) Condition
	// InSubquery renders "x IN (SELECT ...)" against the given subquery.
	InSubquery(sub Subquery) Condition
	// NotInSubquery renders "x NOT IN (SELECT ...)" against the given subquery.
	NotInSubquery(sub Subquery) Condition
	// InTypedSubquery renders "x IN (SELECT ...)" enforcing a single column of
	// type T at compile time.
	InTypedSubquery(sub SelectQuery[Record1[T]]) Condition
	// NotInTypedSubquery renders "x NOT IN (SELECT ...)" enforcing a single
	// column of type T at compile time.
	NotInTypedSubquery(sub SelectQuery[Record1[T]]) Condition
	IsNull() Condition
	IsNotNull() Condition
	IsDistinctFrom(v T) Condition
	IsNotDistinctFrom(v T) Condition
	IsDistinctFromField(other Field[T]) Condition
	IsNotDistinctFromField(other Field[T]) Condition
	Between(lo, hi T) Condition
	NotBetween(lo, hi T) Condition
	BetweenField(lo, hi Field[T]) Condition
	NotBetweenField(lo, hi Field[T]) Condition

	// Field-to-field comparisons. Each compares this field against another
	// field or expression, rendering the right operand as an identifier or
	// expression rather than a bound argument.
	EQField(other Field[T]) Condition
	NEField(other Field[T]) Condition
	GTField(other Field[T]) Condition
	LTField(other Field[T]) Condition
	GEField(other Field[T]) Condition
	LEField(other Field[T]) Condition

	// Aliasing, ordering, and assignment.
	As(alias string) Field[T]
	Asc() OrderField
	Desc() OrderField
	Set(v T) Assignment
	SetField(other Field[T]) Assignment
	SetNull() Assignment
	SetDefault() Assignment
	SetSubquery(sub SelectQuery[Record1[T]]) Assignment
}

// field is the single concrete implementation of Field[T]. It is parameterized
// by an underlying expression node (a column, an alias, or an arithmetic
// expression), to which all rendering is delegated. Operator methods build
// predicate nodes using that expression as the left operand.
type field[T any] struct {
	expr node
	name string
}

func (f field[T]) render(b *builder)     { f.expr.render(b) }
func (f field[T]) Name() string          { return f.name }
func (f field[T]) unwrapExpr() node      { return f.expr }
func (f field[T]) selectFieldScanType(T) {}

// scanTargetProvider is implemented by typed fields that can allocate a scan
// destination of their element type. The dynamic Select uses it to scan each
// projected column into a value of the field's Go type, so dynamic Record rows
// carry the same value types the equivalent typed SelectN projection would
// produce, independent of the driver's native representations.
type scanTargetProvider interface {
	scanTarget() any
}

func (f field[T]) scanTarget() any { return new(T) }

func (f field[T]) wrapScanDest(dst any) sql.Scanner {
	if fs := findFieldScanner(f.expr); fs != nil {
		return fs.wrapScanDest(dst)
	}
	return nil
}

func (f field[T]) bindValue(v any) node {
	if fb := findFieldBinder(f.expr); fb != nil {
		return fb.bindValue(v)
	}
	return bindOf(v)
}

func bindsWithField[T any](expr node, vs []T) []node {
	fb := findFieldBinder(expr)
	out := make([]node, len(vs))
	for i, v := range vs {
		if fb != nil {
			out[i] = fb.bindValue(v)
		} else {
			out[i] = bindOf(v)
		}
	}
	return out
}

func (f field[T]) cmp(op string, v T) Condition {
	return newCondition(&binaryPredicate{left: f.expr, op: op, right: f.bindValue(v)})
}

func (f field[T]) EQ(v T) Condition { return f.cmp("=", v) }
func (f field[T]) NE(v T) Condition { return f.cmp("<>", v) }
func (f field[T]) GT(v T) Condition { return f.cmp(">", v) }
func (f field[T]) LT(v T) Condition { return f.cmp("<", v) }
func (f field[T]) GE(v T) Condition { return f.cmp(">=", v) }
func (f field[T]) LE(v T) Condition { return f.cmp("<=", v) }

func (f field[T]) In(vs ...T) Condition {
	return newCondition(&inPredicate{operand: f.expr, vals: bindsWithField(f.expr, vs)})
}

func (f field[T]) NotIn(vs ...T) Condition {
	return newCondition(&inPredicate{operand: f.expr, vals: bindsWithField(f.expr, vs), negated: true})
}

func (f field[T]) InSubquery(sub Subquery) Condition {
	return newCondition(&inSubqueryPredicate{operand: f.expr, sub: sub})
}

func (f field[T]) NotInSubquery(sub Subquery) Condition {
	return newCondition(&inSubqueryPredicate{operand: f.expr, sub: sub, negated: true})
}

func (f field[T]) InTypedSubquery(sub SelectQuery[Record1[T]]) Condition {
	return f.InSubquery(sub)
}

func (f field[T]) NotInTypedSubquery(sub SelectQuery[Record1[T]]) Condition {
	return f.NotInSubquery(sub)
}

func (f field[T]) IsNull() Condition {
	return newCondition(&nullPredicate{operand: f.expr})
}

func (f field[T]) IsNotNull() Condition {
	return newCondition(&nullPredicate{operand: f.expr, negated: true})
}

func (f field[T]) IsDistinctFrom(v T) Condition {
	return f.cmp("IS DISTINCT FROM", v)
}

func (f field[T]) IsNotDistinctFrom(v T) Condition {
	return f.cmp("IS NOT DISTINCT FROM", v)
}

func (f field[T]) IsDistinctFromField(other Field[T]) Condition {
	return f.cmpField("IS DISTINCT FROM", other)
}

func (f field[T]) IsNotDistinctFromField(other Field[T]) Condition {
	return f.cmpField("IS NOT DISTINCT FROM", other)
}

func (f field[T]) Between(lo, hi T) Condition {
	return newCondition(&betweenPredicate{operand: f.expr, lo: f.bindValue(lo), hi: f.bindValue(hi)})
}

func (f field[T]) NotBetween(lo, hi T) Condition {
	return newCondition(&betweenPredicate{operand: f.expr, lo: f.bindValue(lo), hi: f.bindValue(hi), negated: true})
}

func (f field[T]) BetweenField(lo, hi Field[T]) Condition {
	if isNilNode(lo) || isNilNode(hi) {
		return newCondition(&errNode{err: ErrNilOperand})
	}
	return newCondition(&betweenPredicate{operand: f.expr, lo: exprOf(lo), hi: exprOf(hi)})
}

func (f field[T]) NotBetweenField(lo, hi Field[T]) Condition {
	if isNilNode(lo) || isNilNode(hi) {
		return newCondition(&errNode{err: ErrNilOperand})
	}
	return newCondition(&betweenPredicate{operand: f.expr, lo: exprOf(lo), hi: exprOf(hi), negated: true})
}

// cmpField builds a comparison predicate whose right operand is another field's
// expression node, so the rendered SQL references the other column or expression
// directly instead of binding a value.
func (f field[T]) cmpField(op string, other Field[T]) Condition {
	if isNilNode(other) {
		return newCondition(&errNode{err: ErrNilOperand})
	}
	return newCondition(&binaryPredicate{left: f.expr, op: op, right: exprOf(other)})
}

func (f field[T]) EQField(other Field[T]) Condition { return f.cmpField("=", other) }
func (f field[T]) NEField(other Field[T]) Condition { return f.cmpField("<>", other) }
func (f field[T]) GTField(other Field[T]) Condition { return f.cmpField(">", other) }
func (f field[T]) LTField(other Field[T]) Condition { return f.cmpField("<", other) }
func (f field[T]) GEField(other Field[T]) Condition { return f.cmpField(">=", other) }
func (f field[T]) LEField(other Field[T]) Condition { return f.cmpField("<=", other) }

func (f field[T]) As(alias string) Field[T] {
	return field[T]{expr: &aliasNode{inner: f.expr, alias: alias}, name: alias}
}

func (f field[T]) Asc() OrderField  { return &orderTerm{expr: f.expr, dir: "ASC"} }
func (f field[T]) Desc() OrderField { return &orderTerm{expr: f.expr, dir: "DESC"} }

func (f field[T]) Set(v T) Assignment {
	return &assignmentNode{column: f.name, val: f.bindValue(v)}
}

func (f field[T]) SetField(other Field[T]) Assignment {
	if isNilNode(other) {
		return &assignmentNode{column: f.name, val: &errNode{err: ErrNilOperand}}
	}
	return &assignmentNode{column: f.name, val: exprOf(other)}
}

func (f field[T]) SetNull() Assignment {
	return &assignmentNode{column: f.name, val: &literalNode{sql: "NULL"}}
}

func (f field[T]) SetDefault() Assignment {
	return &assignmentNode{column: f.name, val: defaultExprNode{}}
}

func (f field[T]) SetSubquery(sub SelectQuery[Record1[T]]) Assignment {
	if isNilNode(sub) || sub.selectCore() == nil {
		return &assignmentNode{column: f.name, val: &errNode{err: ErrNilOperand}}
	}
	return &assignmentNode{column: f.name, val: &scalarSubqueryNode{sub: sub}}
}

// NewField builds a typed column field qualified by the owning table's name or
// alias. Generated table code calls this for each column.
func NewField[T any](base TableImpl, name string) Field[T] {
	return field[T]{expr: newColumnNode(base, name), name: name}
}
