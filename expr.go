package gooq

import (
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Expr is a concrete typed SQL expression implementing Field[T] while exposing
// Go 1.27 generic methods such as Cast[U] directly on the value.
type Expr[T any] struct {
	field[T]
}

func findFieldScanner(n node) fieldScanner {
	for n != nil {
		if fs, ok := n.(fieldScanner); ok {
			return fs
		}
		if an, ok := n.(*aliasNode); ok {
			n = an.inner
			continue
		}
		u, ok := n.(exprUnwrapper)
		if !ok {
			return nil
		}
		next := u.unwrapExpr()
		if next == n {
			return nil
		}
		n = next
	}
	return nil
}

func findFieldBinder(n node) fieldBinder {
	for n != nil {
		if fb, ok := n.(fieldBinder); ok {
			return fb
		}
		if an, ok := n.(*aliasNode); ok {
			n = an.inner
			continue
		}
		u, ok := n.(exprUnwrapper)
		if !ok {
			return nil
		}
		next := u.unwrapExpr()
		if next == n {
			return nil
		}
		n = next
	}
	return nil
}

func (e Expr[T]) wrapScanDest(dst any) sql.Scanner {
	if fs := findFieldScanner(e.expr); fs != nil {
		return fs.wrapScanDest(dst)
	}
	return nil
}

// ExprOf wraps any typed Field[T] into a concrete Expr[T].
func ExprOf[T any](f Field[T]) Expr[T] {
	if isNilNode(f) {
		return Expr[T]{field: field[T]{expr: &errNode{err: ErrNilOperand}}}
	}
	return Expr[T]{field: field[T]{expr: f, name: f.Name()}}
}

// Cast renders CAST(expr AS sqlType) and returns a concrete Expr[U].
func (e Expr[T]) Cast[U any](sqlType string) Expr[U] {
	return Expr[U]{field: field[U]{expr: &castNode{inner: e.expr, sqlType: strings.TrimSpace(sqlType)}, name: "cast"}}
}

// AsExpr returns a copy of e aliased to alias while preserving the concrete
// Expr[T] type.
func (e Expr[T]) AsExpr(alias string) Expr[T] {
	return Expr[T]{field: field[T]{expr: &aliasNode{inner: e.expr, alias: alias}, name: alias}}
}

// Val wraps a Go value as a typed bound parameter expression.
func Val[T any](v T) Expr[T] {
	return Expr[T]{field: field[T]{expr: bindOf(v)}}
}

type inlineNode struct {
	val any
}

func (n *inlineNode) render(b *builder) {
	b.writeInlineLiteral(n.val)
}

// Inline wraps a Go value as a safely formatted inline SQL literal expression
// rather than a bound placeholder. Useful for partial-index predicates or
// planner constants.
func Inline[T any](v T) Expr[T] {
	return Expr[T]{field: field[T]{expr: &inlineNode{val: v}}}
}

// SQLInlined renders stmt for its default dialect with every bind argument
// safely formatted inline as a SQL literal (useful for debugging and logging).
func SQLInlined(stmt Statement) (string, error) {
	return SQLInlinedFor(stmt, nil)
}

// SQLInlinedFor renders stmt for dialect d with every bind argument safely
// formatted inline as a SQL literal. When d is nil, the statement's bound
// dialect is used (defaulting to Postgres).
func SQLInlinedFor(stmt Statement, d Dialect) (string, error) {
	if isNilNode(stmt) {
		return "", ErrNilOperand
	}
	if d == nil {
		if bp, ok := stmt.(boundDialectProvider); ok {
			d = bp.boundDialect()
		}
	}
	if d == nil {
		d = Postgres()
	}
	b := newBuilder(d)
	b.inlineAll = true
	stmt.render(b)
	sqlText, _, err := b.result()
	return sqlText, err
}

func (b *builder) writeInlineLiteral(v any) {
	if v == nil {
		b.writeString("NULL")
		return
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || (rv.Kind() == reflect.Pointer && rv.IsNil()) {
		b.writeString("NULL")
		return
	}
	if valuer, ok := v.(driver.Valuer); ok {
		dv, err := valuer.Value()
		if err != nil {
			b.setError(fmt.Errorf("%w: %w", ErrUnsupportedInlineValue, err))
			return
		}
		if dv == nil {
			b.writeString("NULL")
			return
		}
		v = dv
	}
	if b.writeInlinePrimitive(v) {
		return
	}
	b.writeInlineReflect(reflect.ValueOf(v))
}

func (b *builder) writeInlineString(s string) {
	if strings.ContainsRune(s, 0) {
		b.setError(fmt.Errorf("%w: string contains NUL byte", ErrUnsupportedInlineValue))
		return
	}
	if b.dialect.Name() == "postgres" && strings.ContainsRune(s, '\\') {
		// Use PostgreSQL E'...' escape syntax whenever backslashes occur so
		// literal content and quote escaping are invariant under both
		// standard_conforming_strings=on and standard_conforming_strings=off.
		escaped := strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(s)
		b.writeString("E'")
		b.writeString(escaped)
		b.writeString("'")
		return
	}
	b.writeString("'")
	b.writeString(strings.ReplaceAll(s, "'", "''"))
	b.writeString("'")
}

func (b *builder) writeInlinePrimitive(v any) bool {
	switch x := v.(type) {
	case bool:
		b.writeString(b.dialect.boolLiteral(x))
		return true
	case string:
		b.writeInlineString(x)
		return true
	case json.RawMessage:
		if x == nil {
			b.writeString("NULL")
			return true
		}
		b.writeInlineString(string(x))
		return true
	case []byte:
		if x == nil {
			b.writeString("NULL")
			return true
		}
		if b.dialect.Name() == "sqlite" {
			b.writeString("X'")
			b.writeString(hex.EncodeToString(x))
			b.writeString("'")
		} else {
			b.writeString("'\\x")
			b.writeString(hex.EncodeToString(x))
			b.writeString("'::bytea")
		}
		return true
	case time.Time:
		b.writeInlineString(x.UTC().Format(time.RFC3339Nano))
		return true
	default:
		return false
	}
}

func (b *builder) writeInlineReflect(rv reflect.Value) {
	if !rv.IsValid() {
		b.writeString("NULL")
		return
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			b.writeString("NULL")
			return
		}
		b.writeInlineLiteral(rv.Elem().Interface())
		return
	}
	switch rv.Kind() {
	case reflect.Bool:
		b.writeString(b.dialect.boolLiteral(rv.Bool()))
	case reflect.String:
		b.writeInlineString(rv.String())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		b.writeString(strconv.FormatInt(rv.Int(), 10))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		b.writeString(strconv.FormatUint(rv.Uint(), 10))
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			b.setError(fmt.Errorf("%w: non-finite float", ErrUnsupportedInlineValue))
			return
		}
		b.writeString(strconv.FormatFloat(f, 'g', -1, 64))
	default:
		b.setError(fmt.Errorf("%w: %s", ErrUnsupportedInlineValue, rv.Type()))
	}
}

// CaseValueBuilder accumulates branches of a simple "CASE subject WHEN v THEN r
// ... ELSE d END" expression using copy-on-write cloning.
type CaseValueBuilder[K, T any] struct {
	node *caseNode
}

// CaseValue begins a simple CASE expression comparing subject against typed
// keys K and producing values of type T.
func CaseValue[K, T any](subject Field[K]) CaseValueBuilder[K, T] {
	var subj node = subject
	if isNilNode(subject) {
		subj = &errNode{err: ErrNilOperand}
	}
	return CaseValueBuilder[K, T]{
		node: &caseNode{
			subject:     subj,
			pgParamType: postgresSQLTypeForReflect(reflect.TypeFor[T]()),
		},
	}
}

// When adds a "WHEN key THEN val" branch binding both key and val.
func (c CaseValueBuilder[K, T]) When(key K, then T) CaseValueBuilder[K, T] {
	cp := c.node.clone()
	cp.whens = append(cp.whens, caseWhen{cond: bindOf(key), then: bindOf(then)})
	return CaseValueBuilder[K, T]{node: cp}
}

// WhenField adds a "WHEN key THEN field" branch.
func (c CaseValueBuilder[K, T]) WhenField(key K, then Field[T]) CaseValueBuilder[K, T] {
	cp := c.node.clone()
	var t node = then
	if isNilNode(then) {
		t = &errNode{err: ErrNilOperand}
	}
	cp.whens = append(cp.whens, caseWhen{cond: bindOf(key), then: t})
	return CaseValueBuilder[K, T]{node: cp}
}

// Else sets the ELSE branch to a bound value.
func (c CaseValueBuilder[K, T]) Else(v T) CaseValueBuilder[K, T] {
	cp := c.node.clone()
	cp.hasElse = true
	cp.elseVal = bindOf(v)
	return CaseValueBuilder[K, T]{node: cp}
}

// ElseField sets the ELSE branch to a typed field or expression.
func (c CaseValueBuilder[K, T]) ElseField(f Field[T]) CaseValueBuilder[K, T] {
	cp := c.node.clone()
	cp.hasElse = true
	if isNilNode(f) {
		cp.elseVal = &errNode{err: ErrNilOperand}
	} else {
		cp.elseVal = f
	}
	return CaseValueBuilder[K, T]{node: cp}
}

// End finalises the simple CASE expression and returns it as an Expr[T].
func (c CaseValueBuilder[K, T]) End() Expr[T] {
	return Expr[T]{field: field[T]{expr: c.node.clone(), name: "case"}}
}
