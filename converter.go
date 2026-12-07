package gooq

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Converter maps bidirectionally between a database column type DB and a domain
// Go type U.
type Converter[DB, U any] interface {
	From(dbVal DB) (U, error)
	To(userVal U) (DB, error)
}

// ConverterFuncs adapts a pair of functions into a Converter[DB, U].
type ConverterFuncs[DB, U any] struct {
	FromFunc func(DB) (U, error)
	ToFunc   func(U) (DB, error)
}

func (c ConverterFuncs[DB, U]) From(dbVal DB) (U, error) {
	if c.FromFunc == nil {
		var zero U
		return zero, ErrNilConverter
	}
	return c.FromFunc(dbVal)
}

func (c ConverterFuncs[DB, U]) To(userVal U) (DB, error) {
	if c.ToFunc == nil {
		var zero DB
		return zero, ErrNilConverter
	}
	return c.ToFunc(userVal)
}

type convertedField[DB, U any] struct {
	expr node
	name string
	conv Converter[DB, U]
	err  error
}

// ConvertedField wraps a typed database column Field[DB] with conv so
// predicates, assignments, and SELECT/RETURNING scans operate on user type U
// while binding and scanning DB values under the hood.
func ConvertedField[DB, U any](f Field[DB], conv Converter[DB, U]) Field[U] {
	if isNilNode(f) {
		return convertedField[DB, U]{expr: &errNode{err: ErrNilOperand}, err: ErrNilOperand}
	}
	if isNilConverter(conv) {
		return convertedField[DB, U]{expr: &errNode{err: ErrNilConverter}, name: f.Name(), err: ErrNilConverter}
	}
	return convertedField[DB, U]{expr: exprOf(f), name: f.Name(), conv: conv}
}

func isNilConverter[DB, U any](c Converter[DB, U]) bool {
	if c == nil {
		return true
	}
	return isNilInterface(c)
}

func (f convertedField[DB, U]) render(b *builder) {
	if f.err != nil {
		b.setError(f.err)
		return
	}
	f.expr.render(b)
}

func (f convertedField[DB, U]) Name() string          { return f.name }
func (f convertedField[DB, U]) unwrapExpr() node      { return f.expr }
func (f convertedField[DB, U]) selectFieldScanType(U) {}
func (f convertedField[DB, U]) scanTarget() any       { return new(U) }
func (f convertedField[DB, U]) wrapScanDest(dst any) sql.Scanner {
	switch dst.(type) {
	case *U, **U, *sql.Null[U]:
		return &convertedScanTarget[DB, U]{dst: dst, conv: f.conv, err: f.err}
	default:
		return nil
	}
}

func (f convertedField[DB, U]) bindValue(v any) node {
	if v == nil {
		return bindOf(nil)
	}
	if uv, ok := v.(U); ok {
		return f.bindUser(uv)
	}
	if nu, ok := v.(sql.Null[U]); ok {
		if !nu.Valid {
			return &literalNode{sql: "NULL"}
		}
		return f.bindUser(nu.V)
	}
	return bindOf(v)
}

func (f convertedField[DB, U]) bindUser(v U) node {
	if f.err != nil {
		return &errNode{err: f.err}
	}
	dbVal, err := f.conv.To(v)
	if err != nil {
		return &errNode{err: err}
	}
	return bindOf(dbVal)
}

func (f convertedField[DB, U]) cmp(op string, v U) Condition {
	return newCondition(&binaryPredicate{left: f.expr, op: op, right: f.bindUser(v)})
}

func (f convertedField[DB, U]) cmpField(op string, other Field[U]) Condition {
	if isNilNode(other) {
		return newCondition(&errNode{err: ErrNilOperand})
	}
	return newCondition(&binaryPredicate{left: f.expr, op: op, right: exprOf(other)})
}

func (f convertedField[DB, U]) EQ(v U) Condition { return f.cmp("=", v) }
func (f convertedField[DB, U]) NE(v U) Condition { return f.cmp("<>", v) }
func (f convertedField[DB, U]) GT(v U) Condition { return f.cmp(">", v) }
func (f convertedField[DB, U]) LT(v U) Condition { return f.cmp("<", v) }
func (f convertedField[DB, U]) GE(v U) Condition { return f.cmp(">=", v) }
func (f convertedField[DB, U]) LE(v U) Condition { return f.cmp("<=", v) }

func (f convertedField[DB, U]) In(vs ...U) Condition {
	nodes := make([]node, len(vs))
	for i, v := range vs {
		nodes[i] = f.bindUser(v)
	}
	return newCondition(&inPredicate{operand: f.expr, vals: nodes})
}

func (f convertedField[DB, U]) NotIn(vs ...U) Condition {
	nodes := make([]node, len(vs))
	for i, v := range vs {
		nodes[i] = f.bindUser(v)
	}
	return newCondition(&inPredicate{operand: f.expr, vals: nodes, negated: true})
}

func (f convertedField[DB, U]) InSubquery(sub Subquery) Condition {
	return newCondition(&inSubqueryPredicate{operand: f.expr, sub: sub})
}

func (f convertedField[DB, U]) NotInSubquery(sub Subquery) Condition {
	return newCondition(&inSubqueryPredicate{operand: f.expr, sub: sub, negated: true})
}

func (f convertedField[DB, U]) InTypedSubquery(sub SelectQuery[Record1[U]]) Condition {
	return f.InSubquery(sub)
}

func (f convertedField[DB, U]) NotInTypedSubquery(sub SelectQuery[Record1[U]]) Condition {
	return f.NotInSubquery(sub)
}

func (f convertedField[DB, U]) IsNull() Condition {
	return newCondition(&nullPredicate{operand: f.expr})
}
func (f convertedField[DB, U]) IsNotNull() Condition {
	return newCondition(&nullPredicate{operand: f.expr, negated: true})
}
func (f convertedField[DB, U]) IsDistinctFrom(v U) Condition {
	return f.cmp("IS DISTINCT FROM", v)
}
func (f convertedField[DB, U]) IsNotDistinctFrom(v U) Condition {
	return f.cmp("IS NOT DISTINCT FROM", v)
}
func (f convertedField[DB, U]) IsDistinctFromField(other Field[U]) Condition {
	return f.cmpField("IS DISTINCT FROM", other)
}
func (f convertedField[DB, U]) IsNotDistinctFromField(other Field[U]) Condition {
	return f.cmpField("IS NOT DISTINCT FROM", other)
}
func (f convertedField[DB, U]) Between(lo, hi U) Condition {
	return newCondition(&betweenPredicate{operand: f.expr, lo: f.bindUser(lo), hi: f.bindUser(hi)})
}
func (f convertedField[DB, U]) NotBetween(lo, hi U) Condition {
	return newCondition(&betweenPredicate{operand: f.expr, lo: f.bindUser(lo), hi: f.bindUser(hi), negated: true})
}
func (f convertedField[DB, U]) BetweenField(lo, hi Field[U]) Condition {
	if isNilNode(lo) || isNilNode(hi) {
		return newCondition(&errNode{err: ErrNilOperand})
	}
	return newCondition(&betweenPredicate{operand: f.expr, lo: exprOf(lo), hi: exprOf(hi)})
}
func (f convertedField[DB, U]) NotBetweenField(lo, hi Field[U]) Condition {
	if isNilNode(lo) || isNilNode(hi) {
		return newCondition(&errNode{err: ErrNilOperand})
	}
	return newCondition(&betweenPredicate{operand: f.expr, lo: exprOf(lo), hi: exprOf(hi), negated: true})
}

func (f convertedField[DB, U]) EQField(other Field[U]) Condition { return f.cmpField("=", other) }
func (f convertedField[DB, U]) NEField(other Field[U]) Condition { return f.cmpField("<>", other) }
func (f convertedField[DB, U]) GTField(other Field[U]) Condition { return f.cmpField(">", other) }
func (f convertedField[DB, U]) LTField(other Field[U]) Condition { return f.cmpField("<", other) }
func (f convertedField[DB, U]) GEField(other Field[U]) Condition { return f.cmpField(">=", other) }
func (f convertedField[DB, U]) LEField(other Field[U]) Condition { return f.cmpField("<=", other) }

func (f convertedField[DB, U]) As(alias string) Field[U] {
	return convertedField[DB, U]{expr: &aliasNode{inner: f.expr, alias: alias}, name: alias, conv: f.conv, err: f.err}
}

func (f convertedField[DB, U]) Asc() OrderField  { return &orderTerm{expr: f.expr, dir: "ASC"} }
func (f convertedField[DB, U]) Desc() OrderField { return &orderTerm{expr: f.expr, dir: "DESC"} }
func (f convertedField[DB, U]) Set(v U) Assignment {
	return &assignmentNode{column: f.name, val: f.bindUser(v)}
}
func (f convertedField[DB, U]) SetField(other Field[U]) Assignment {
	if isNilNode(other) {
		return &assignmentNode{column: f.name, val: &errNode{err: ErrNilOperand}}
	}
	return &assignmentNode{column: f.name, val: exprOf(other)}
}
func (f convertedField[DB, U]) SetNull() Assignment {
	return &assignmentNode{column: f.name, val: &literalNode{sql: "NULL"}}
}
func (f convertedField[DB, U]) SetDefault() Assignment {
	return &assignmentNode{column: f.name, val: defaultExprNode{}}
}
func (f convertedField[DB, U]) SetSubquery(sub SelectQuery[Record1[U]]) Assignment {
	if isNilNode(sub) || sub.selectCore() == nil {
		return &assignmentNode{column: f.name, val: &errNode{err: ErrNilOperand}}
	}
	return &assignmentNode{column: f.name, val: &scalarSubqueryNode{sub: sub}}
}

type convertedScanTarget[DB, U any] struct {
	dst  any
	conv Converter[DB, U]
	err  error
}

func (t *convertedScanTarget[DB, U]) Scan(src any) error {
	if t.err != nil {
		return t.err
	}
	if src == nil {
		switch p := t.dst.(type) {
		case **U:
			*p = nil
			return nil
		case *sql.Null[U]:
			*p = sql.Null[U]{}
			return nil
		}
	}
	var raw DB
	if wt := wrapScanTarget(&raw); wt != nil {
		if err := wt.Scan(src); err != nil {
			return err
		}
	} else if err := sql.ConvertAssign(driver.ScanContext{}, &raw, src); err != nil {
		return err
	}
	userVal, err := t.conv.From(raw)
	if err != nil {
		return err
	}
	switch p := t.dst.(type) {
	case *U:
		*p = userVal
	case **U:
		v := userVal
		*p = &v
	case *sql.Null[U]:
		*p = sql.Null[U]{V: userVal, Valid: true}
	default:
		return fmt.Errorf("gooq: converted scan target expected *%T, got %T", userVal, t.dst)
	}
	return nil
}

// SQLType pairs a compile-time Go type T with its dialect-aware SQL type names
// for PostgreSQL and SQLite, used by CastType.
type SQLType[T any] struct {
	pgName     string
	sqliteName string
}

// Built-in dialect-aware SQLType descriptors.
var (
	SQLText        = SQLType[string]{pgName: "TEXT", sqliteName: "TEXT"}
	SQLInt4        = SQLType[int32]{pgName: "INTEGER", sqliteName: "INTEGER"}
	SQLInt8        = SQLType[int64]{pgName: "BIGINT", sqliteName: "INTEGER"}
	SQLFloat8      = SQLType[float64]{pgName: "DOUBLE PRECISION", sqliteName: "REAL"}
	SQLBool        = SQLType[bool]{pgName: "BOOLEAN", sqliteName: "INTEGER"}
	SQLNumeric     = SQLType[string]{pgName: "NUMERIC", sqliteName: "NUMERIC"}
	SQLTimestamp   = SQLType[time.Time]{pgName: "TIMESTAMP", sqliteName: "TEXT"}
	SQLTimestamptz = SQLType[time.Time]{pgName: "TIMESTAMPTZ", sqliteName: "TEXT"}
	SQLJSON        = SQLType[json.RawMessage]{pgName: "JSON", sqliteName: "TEXT"}
	SQLJSONB       = SQLType[json.RawMessage]{pgName: "JSONB", sqliteName: "TEXT"}
	SQLUUID        = SQLType[string]{pgName: "UUID", sqliteName: "TEXT"}
	SQLBytea       = SQLType[[]byte]{pgName: "BYTEA", sqliteName: "BLOB"}
)

// CustomSQLType defines a typed SQLType descriptor with separate PostgreSQL and
// SQLite SQL type names. When sqliteName is empty, pgName is used on both.
func CustomSQLType[T any](pgName, sqliteName string) SQLType[T] {
	pgName = strings.TrimSpace(pgName)
	sqliteName = strings.TrimSpace(sqliteName)
	if sqliteName == "" {
		sqliteName = pgName
	}
	return SQLType[T]{pgName: pgName, sqliteName: sqliteName}
}

// NameFor returns the SQL type name for dialect d (defaulting to PostgreSQL
// when d is nil).
func (t SQLType[T]) NameFor(d Dialect) string {
	if d != nil && d.Name() == "sqlite" {
		return t.sqliteName
	}
	return t.pgName
}

type dialectCastNode[U any] struct {
	inner   node
	sqlType SQLType[U]
}

func (n *dialectCastNode[U]) render(b *builder) {
	if isNilNode(n.inner) {
		b.setError(ErrNilOperand)
		return
	}
	typeName := strings.TrimSpace(n.sqlType.NameFor(b.dialect))
	if typeName == "" {
		b.setError(ErrInvalidSQLType)
		return
	}
	b.writeString("CAST(")
	n.inner.render(b)
	b.writeString(" AS ")
	b.writeString(typeName)
	b.writeString(")")
}

// CastType casts f to the dialect-aware SQL type t, inferring Go result type U
// from t (for example CastType(Book.Price, SQLInt8) -> Expr[int64]).
func CastType[U any](f AnyField, t SQLType[U]) Expr[U] {
	if isNilNode(f) {
		return Expr[U]{field: field[U]{expr: &errNode{err: ErrNilOperand}, name: "cast"}}
	}
	return Expr[U]{field: field[U]{expr: &dialectCastNode[U]{inner: exprOf(f), sqlType: t}, name: "cast"}}
}

// CastType casts this Expr[T] to the dialect-aware SQL type t, returning Expr[U].
func (e Expr[T]) CastType[U any](t SQLType[U]) Expr[U] {
	return Expr[U]{field: field[U]{expr: &dialectCastNode[U]{inner: e.expr, sqlType: t}, name: "cast"}}
}
