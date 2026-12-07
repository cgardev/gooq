package gooq

import (
	"database/sql"
	"encoding/json"
	"time"
)

// NullField is a nullable typed SQL column or expression whose underlying value
// type is T and whose scanned Go type is sql.Null[T]. Predicates take T
// directly so WHERE clauses do not need sql.Null[T] wrappers, while Select1..22,
// Returning1..6, Columns1..8, and Record.Field automatically infer sql.Null[T].
type NullField[T any] interface {
	SelectField[sql.Null[T]]

	EQ(v T) Condition
	NE(v T) Condition
	GT(v T) Condition
	LT(v T) Condition
	GE(v T) Condition
	LE(v T) Condition

	In(vs ...T) Condition
	NotIn(vs ...T) Condition
	InSubquery(sub Subquery) Condition
	NotInSubquery(sub Subquery) Condition
	InTypedSubquery(sub SelectQuery[Record1[T]]) Condition
	NotInTypedSubquery(sub SelectQuery[Record1[T]]) Condition
	IsNull() Condition
	IsNotNull() Condition
	IsDistinctFrom(v T) Condition
	IsNotDistinctFrom(v T) Condition
	IsDistinctFromField(other Field[T]) Condition
	IsNotDistinctFromField(other Field[T]) Condition
	IsDistinctFromNullField(other NullField[T]) Condition
	IsNotDistinctFromNullField(other NullField[T]) Condition
	Between(lo, hi T) Condition
	NotBetween(lo, hi T) Condition
	BetweenField(lo, hi Field[T]) Condition
	NotBetweenField(lo, hi Field[T]) Condition

	EQField(other Field[T]) Condition
	NEField(other Field[T]) Condition
	GTField(other Field[T]) Condition
	LTField(other Field[T]) Condition
	GEField(other Field[T]) Condition
	LEField(other Field[T]) Condition
	EQNullField(other NullField[T]) Condition
	NENullField(other NullField[T]) Condition
	GTNullField(other NullField[T]) Condition
	LTNullField(other NullField[T]) Condition
	GENullField(other NullField[T]) Condition
	LENullField(other NullField[T]) Condition

	// Coalesce lifts this nullable field into a non-null Field[T] via
	// COALESCE(expr, fallback).
	Coalesce(fallback T) Field[T]
	// CoalesceField lifts this nullable field into a non-null Field[T] via
	// COALESCE(expr, fallback).
	CoalesceField(fallback Field[T]) Field[T]

	As(alias string) NullField[T]
	Asc() OrderField
	Desc() OrderField
	Set(v T) Assignment
	SetValue(v sql.Null[T]) Assignment
	SetField(other Field[T]) Assignment
	SetNullField(other NullField[T]) Assignment
	SetNull() Assignment
	SetDefault() Assignment
	SetSubquery(sub SelectQuery[Record1[T]]) Assignment
}

type nullField[T any] struct {
	expr node
	name string
}

func (f nullField[T]) render(b *builder)               { f.expr.render(b) }
func (f nullField[T]) Name() string                    { return f.name }
func (f nullField[T]) unwrapExpr() node                { return f.expr }
func (f nullField[T]) selectFieldScanType(sql.Null[T]) {}
func (f nullField[T]) scanTarget() any                 { return new(sql.Null[T]) }
func (f nullField[T]) wrapScanDest(dst any) sql.Scanner {
	if fs := findFieldScanner(f.expr); fs != nil {
		return fs.wrapScanDest(dst)
	}
	return nil
}
func (f nullField[T]) bindValue(v any) node {
	if fb := findFieldBinder(f.expr); fb != nil {
		return fb.bindValue(v)
	}
	return bindOf(v)
}
func (f nullField[T]) cmp(op string, v T) Condition {
	return newCondition(&binaryPredicate{left: f.expr, op: op, right: f.bindValue(v)})
}
func (f nullField[T]) EQ(v T) Condition { return f.cmp("=", v) }
func (f nullField[T]) NE(v T) Condition { return f.cmp("<>", v) }
func (f nullField[T]) GT(v T) Condition { return f.cmp(">", v) }
func (f nullField[T]) LT(v T) Condition { return f.cmp("<", v) }
func (f nullField[T]) GE(v T) Condition { return f.cmp(">=", v) }
func (f nullField[T]) LE(v T) Condition { return f.cmp("<=", v) }
func (f nullField[T]) In(vs ...T) Condition {
	return newCondition(&inPredicate{operand: f.expr, vals: bindsWithField(f.expr, vs)})
}
func (f nullField[T]) NotIn(vs ...T) Condition {
	return newCondition(&inPredicate{operand: f.expr, vals: bindsWithField(f.expr, vs), negated: true})
}
func (f nullField[T]) InSubquery(sub Subquery) Condition {
	return newCondition(&inSubqueryPredicate{operand: f.expr, sub: sub})
}
func (f nullField[T]) NotInSubquery(sub Subquery) Condition {
	return newCondition(&inSubqueryPredicate{operand: f.expr, sub: sub, negated: true})
}
func (f nullField[T]) InTypedSubquery(sub SelectQuery[Record1[T]]) Condition {
	return f.InSubquery(sub)
}
func (f nullField[T]) NotInTypedSubquery(sub SelectQuery[Record1[T]]) Condition {
	return f.NotInSubquery(sub)
}
func (f nullField[T]) IsNull() Condition { return newCondition(&nullPredicate{operand: f.expr}) }
func (f nullField[T]) IsNotNull() Condition {
	return newCondition(&nullPredicate{operand: f.expr, negated: true})
}
func (f nullField[T]) IsDistinctFrom(v T) Condition    { return f.cmp("IS DISTINCT FROM", v) }
func (f nullField[T]) IsNotDistinctFrom(v T) Condition { return f.cmp("IS NOT DISTINCT FROM", v) }

func (f nullField[T]) cmpNode(op string, other node) Condition {
	if isNilNode(other) {
		return newCondition(&errNode{err: ErrNilOperand})
	}
	return newCondition(&binaryPredicate{left: f.expr, op: op, right: exprOf(other)})
}

func (f nullField[T]) IsDistinctFromField(other Field[T]) Condition {
	return f.cmpNode("IS DISTINCT FROM", other)
}
func (f nullField[T]) IsNotDistinctFromField(other Field[T]) Condition {
	return f.cmpNode("IS NOT DISTINCT FROM", other)
}
func (f nullField[T]) IsDistinctFromNullField(other NullField[T]) Condition {
	return f.cmpNode("IS DISTINCT FROM", other)
}
func (f nullField[T]) IsNotDistinctFromNullField(other NullField[T]) Condition {
	return f.cmpNode("IS NOT DISTINCT FROM", other)
}
func (f nullField[T]) Between(lo, hi T) Condition {
	return newCondition(&betweenPredicate{operand: f.expr, lo: f.bindValue(lo), hi: f.bindValue(hi)})
}
func (f nullField[T]) NotBetween(lo, hi T) Condition {
	return newCondition(&betweenPredicate{operand: f.expr, lo: f.bindValue(lo), hi: f.bindValue(hi), negated: true})
}
func (f nullField[T]) BetweenField(lo, hi Field[T]) Condition {
	if isNilNode(lo) || isNilNode(hi) {
		return newCondition(&errNode{err: ErrNilOperand})
	}
	return newCondition(&betweenPredicate{operand: f.expr, lo: exprOf(lo), hi: exprOf(hi)})
}
func (f nullField[T]) NotBetweenField(lo, hi Field[T]) Condition {
	if isNilNode(lo) || isNilNode(hi) {
		return newCondition(&errNode{err: ErrNilOperand})
	}
	return newCondition(&betweenPredicate{operand: f.expr, lo: exprOf(lo), hi: exprOf(hi), negated: true})
}

func (f nullField[T]) EQField(other Field[T]) Condition         { return f.cmpNode("=", other) }
func (f nullField[T]) NEField(other Field[T]) Condition         { return f.cmpNode("<>", other) }
func (f nullField[T]) GTField(other Field[T]) Condition         { return f.cmpNode(">", other) }
func (f nullField[T]) LTField(other Field[T]) Condition         { return f.cmpNode("<", other) }
func (f nullField[T]) GEField(other Field[T]) Condition         { return f.cmpNode(">=", other) }
func (f nullField[T]) LEField(other Field[T]) Condition         { return f.cmpNode("<=", other) }
func (f nullField[T]) EQNullField(other NullField[T]) Condition { return f.cmpNode("=", other) }
func (f nullField[T]) NENullField(other NullField[T]) Condition { return f.cmpNode("<>", other) }
func (f nullField[T]) GTNullField(other NullField[T]) Condition { return f.cmpNode(">", other) }
func (f nullField[T]) LTNullField(other NullField[T]) Condition { return f.cmpNode("<", other) }
func (f nullField[T]) GENullField(other NullField[T]) Condition { return f.cmpNode(">=", other) }
func (f nullField[T]) LENullField(other NullField[T]) Condition { return f.cmpNode("<=", other) }

func (f nullField[T]) Coalesce(fallback T) Field[T] {
	return field[T]{expr: &funcNode{name: "COALESCE", args: []node{f.expr, f.bindValue(fallback)}}, name: "coalesce"}
}

func (f nullField[T]) CoalesceField(fallback Field[T]) Field[T] {
	if isNilNode(fallback) {
		return field[T]{expr: &errNode{err: ErrNilOperand}, name: "coalesce"}
	}
	return field[T]{expr: &funcNode{name: "COALESCE", args: []node{f.expr, exprOf(fallback)}}, name: "coalesce"}
}

func (f nullField[T]) As(alias string) NullField[T] {
	return nullField[T]{expr: &aliasNode{inner: f.expr, alias: alias}, name: alias}
}
func (f nullField[T]) Asc() OrderField  { return &orderTerm{expr: f.expr, dir: "ASC"} }
func (f nullField[T]) Desc() OrderField { return &orderTerm{expr: f.expr, dir: "DESC"} }
func (f nullField[T]) Set(v T) Assignment {
	return &assignmentNode{column: f.name, val: f.bindValue(v)}
}
func (f nullField[T]) SetValue(v sql.Null[T]) Assignment {
	if !v.Valid {
		return f.SetNull()
	}
	return f.Set(v.V)
}
func (f nullField[T]) SetField(other Field[T]) Assignment {
	if isNilNode(other) {
		return &assignmentNode{column: f.name, val: &errNode{err: ErrNilOperand}}
	}
	return &assignmentNode{column: f.name, val: exprOf(other)}
}
func (f nullField[T]) SetNullField(other NullField[T]) Assignment {
	if isNilNode(other) {
		return &assignmentNode{column: f.name, val: &errNode{err: ErrNilOperand}}
	}
	return &assignmentNode{column: f.name, val: exprOf(other)}
}
func (f nullField[T]) SetNull() Assignment {
	return &assignmentNode{column: f.name, val: &literalNode{sql: "NULL"}}
}
func (f nullField[T]) SetDefault() Assignment {
	return &assignmentNode{column: f.name, val: defaultExprNode{}}
}
func (f nullField[T]) SetSubquery(sub SelectQuery[Record1[T]]) Assignment {
	if isNilNode(sub) || sub.selectCore() == nil {
		return &assignmentNode{column: f.name, val: &errNode{err: ErrNilOperand}}
	}
	return &assignmentNode{column: f.name, val: &scalarSubqueryNode{sub: sub}}
}

// NewNullField builds a qualified nullable column field scanning into sql.Null[T].
func NewNullField[T any](base TableImpl, name string) NullField[T] {
	return nullField[T]{expr: newColumnNode(base, name), name: name}
}

// Nullable lifts a non-null Field[T] into a NullField[T] scanning into
// sql.Null[T], useful for projecting non-null columns from the nullable side
// of a LEFT JOIN or FULL JOIN.
func Nullable[T any](f Field[T]) NullField[T] {
	if isNilNode(f) {
		return nullField[T]{expr: &errNode{err: ErrNilOperand}}
	}
	return nullField[T]{expr: exprOf(f), name: f.Name()}
}

// NullStringField is a nullable StringField scanning into sql.Null[string].
type NullStringField interface {
	NullField[string]
	Like(pattern string) Condition
	NotLike(pattern string) Condition
	ILike(pattern string) Condition
	Contains(text string) Condition
	StartsWith(text string) Condition
	EndsWith(text string) Condition
	Concat(others ...any) NullStringField
	Substring(start, length int) NullStringField
	SubstringFrom(start int) NullStringField
	Replace(search, replacement string) NullStringField
	Position(text string) NullNumericField[int64]
	CoalesceString(fallback string) StringField
	AliasAs(alias string) NullStringField
}

type nullStringField struct {
	nullField[string]
}

func (s nullStringField) Like(pattern string) Condition {
	return newCondition(&likePredicate{operand: s.expr, op: "LIKE", pattern: bindOf(pattern)})
}
func (s nullStringField) NotLike(pattern string) Condition {
	return newCondition(&likePredicate{operand: s.expr, op: "NOT LIKE", pattern: bindOf(pattern)})
}
func (s nullStringField) ILike(pattern string) Condition {
	return newCondition(&ilikePredicate{operand: s.expr, pattern: bindOf(pattern)})
}
func (s nullStringField) likeEscaped(pattern string) Condition {
	return newCondition(&likeEscapedPredicate{operand: s.expr, pattern: bindOf(pattern)})
}
func (s nullStringField) Contains(text string) Condition {
	return s.likeEscaped("%" + escapeLikeText(text) + "%")
}
func (s nullStringField) StartsWith(text string) Condition {
	return s.likeEscaped(escapeLikeText(text) + "%")
}
func (s nullStringField) EndsWith(text string) Condition {
	return s.likeEscaped("%" + escapeLikeText(text))
}
func (s nullStringField) Concat(others ...any) NullStringField {
	parts := make([]node, 0, len(others)+1)
	parts = append(parts, s.expr)
	for _, o := range others {
		parts = append(parts, exprOf(o))
	}
	return nullStringField{nullField: nullField[string]{expr: &concatExpr{parts: parts}, name: s.name}}
}
func (s nullStringField) Substring(start, length int) NullStringField {
	args := []node{s.expr, bindOf(int32(start)), bindOf(int32(length))}
	return nullStringField{nullField: nullField[string]{expr: &funcNode{name: "SUBSTR", args: args}, name: s.name}}
}
func (s nullStringField) SubstringFrom(start int) NullStringField {
	args := []node{s.expr, bindOf(int32(start))}
	return nullStringField{nullField: nullField[string]{expr: &funcNode{name: "SUBSTR", args: args}, name: s.name}}
}
func (s nullStringField) Replace(search, replacement string) NullStringField {
	args := []node{s.expr, bindOf(search), bindOf(replacement)}
	return nullStringField{nullField: nullField[string]{expr: &funcNode{name: "REPLACE", args: args}, name: s.name}}
}
func (s nullStringField) Position(text string) NullNumericField[int64] {
	return nullNumericField[int64]{nullField: nullField[int64]{expr: &positionExpr{operand: s.expr, text: bindOf(text)}, name: s.name}}
}
func (s nullStringField) CoalesceString(fallback string) StringField {
	return stringField{field: field[string]{expr: &funcNode{name: "COALESCE", args: []node{s.expr, bindOf(fallback)}}, name: "coalesce"}}
}
func (s nullStringField) AliasAs(alias string) NullStringField {
	return nullStringField{nullField: nullField[string]{expr: &aliasNode{inner: s.expr, alias: alias}, name: alias}}
}

// NewNullStringField builds a qualified nullable text column field.
func NewNullStringField(base TableImpl, name string) NullStringField {
	return nullStringField{nullField: nullField[string]{expr: newColumnNode(base, name), name: name}}
}

// NullNumericField is a nullable NumericField[T] scanning into sql.Null[T].
type NullNumericField[T any] interface {
	NullField[T]
	Add(v T) NullNumericField[T]
	Sub(v T) NullNumericField[T]
	Mul(v T) NullNumericField[T]
	Div(v T) NullNumericField[T]
	ModVal(v T) NullNumericField[T]

	AddField(other Field[T]) NullNumericField[T]
	SubField(other Field[T]) NullNumericField[T]
	MulField(other Field[T]) NullNumericField[T]
	DivField(other Field[T]) NullNumericField[T]
	ModField(other Field[T]) NullNumericField[T]

	AddNullField(other NullField[T]) NullNumericField[T]
	SubNullField(other NullField[T]) NullNumericField[T]
	MulNullField(other NullField[T]) NullNumericField[T]
	DivNullField(other NullField[T]) NullNumericField[T]
	ModNullField(other NullField[T]) NullNumericField[T]

	Neg() NullNumericField[T]
	CoalesceNumeric(fallback T) NumericField[T]
	AliasAs(alias string) NullNumericField[T]
}

type nullNumericField[T any] struct {
	nullField[T]
}

func (n nullNumericField[T]) arith(op string, v T) NullNumericField[T] {
	return nullNumericField[T]{nullField: nullField[T]{expr: &arithExpr{left: n.expr, op: op, right: bindOf(v)}, name: n.name}}
}
func (n nullNumericField[T]) arithNode(op string, other node) NullNumericField[T] {
	if isNilNode(other) {
		return nullNumericField[T]{nullField: nullField[T]{expr: &errNode{err: ErrNilOperand}, name: n.name}}
	}
	return nullNumericField[T]{nullField: nullField[T]{expr: &arithExpr{left: n.expr, op: op, right: exprOf(other)}, name: n.name}}
}

func (n nullNumericField[T]) Add(v T) NullNumericField[T]    { return n.arith("+", v) }
func (n nullNumericField[T]) Sub(v T) NullNumericField[T]    { return n.arith("-", v) }
func (n nullNumericField[T]) Mul(v T) NullNumericField[T]    { return n.arith("*", v) }
func (n nullNumericField[T]) Div(v T) NullNumericField[T]    { return n.arith("/", v) }
func (n nullNumericField[T]) ModVal(v T) NullNumericField[T] { return n.arith("%", v) }
func (n nullNumericField[T]) AddField(other Field[T]) NullNumericField[T] {
	return n.arithNode("+", other)
}
func (n nullNumericField[T]) SubField(other Field[T]) NullNumericField[T] {
	return n.arithNode("-", other)
}
func (n nullNumericField[T]) MulField(other Field[T]) NullNumericField[T] {
	return n.arithNode("*", other)
}
func (n nullNumericField[T]) DivField(other Field[T]) NullNumericField[T] {
	return n.arithNode("/", other)
}
func (n nullNumericField[T]) ModField(other Field[T]) NullNumericField[T] {
	return n.arithNode("%", other)
}
func (n nullNumericField[T]) AddNullField(o NullField[T]) NullNumericField[T] {
	return n.arithNode("+", o)
}
func (n nullNumericField[T]) SubNullField(o NullField[T]) NullNumericField[T] {
	return n.arithNode("-", o)
}
func (n nullNumericField[T]) MulNullField(o NullField[T]) NullNumericField[T] {
	return n.arithNode("*", o)
}
func (n nullNumericField[T]) DivNullField(o NullField[T]) NullNumericField[T] {
	return n.arithNode("/", o)
}
func (n nullNumericField[T]) ModNullField(o NullField[T]) NullNumericField[T] {
	return n.arithNode("%", o)
}
func (n nullNumericField[T]) Neg() NullNumericField[T] {
	return nullNumericField[T]{nullField: nullField[T]{expr: &negExpr{operand: n.expr}, name: n.name}}
}
func (n nullNumericField[T]) CoalesceNumeric(fallback T) NumericField[T] {
	return numericField[T]{field: field[T]{expr: &funcNode{name: "COALESCE", args: []node{n.expr, bindOf(fallback)}}, name: "coalesce"}}
}
func (n nullNumericField[T]) AliasAs(alias string) NullNumericField[T] {
	return nullNumericField[T]{nullField: nullField[T]{expr: &aliasNode{inner: n.expr, alias: alias}, name: alias}}
}

// NewNullNumericField builds a qualified nullable numeric column field.
func NewNullNumericField[T any](base TableImpl, name string) NullNumericField[T] {
	return nullNumericField[T]{nullField: nullField[T]{expr: newColumnNode(base, name), name: name}}
}

// NullTemporalField is a nullable TemporalField scanning into sql.Null[time.Time].
type NullTemporalField interface {
	NullField[time.Time]
	Year() NullNumericField[int64]
	Month() NullNumericField[int64]
	Day() NullNumericField[int64]
	Hour() NullNumericField[int64]
	Minute() NullNumericField[int64]
	Second() NullNumericField[int64]

	AddYears(count int) NullTemporalField
	AddMonths(count int) NullTemporalField
	AddDays(count int) NullTemporalField
	AddHours(count int) NullTemporalField
	AddMinutes(count int) NullTemporalField
	AddSeconds(count int) NullTemporalField
	CoalesceTemporal(fallback time.Time) TemporalField
	AliasAs(alias string) NullTemporalField
}

type nullTemporalField struct {
	nullField[time.Time]
}

func (t nullTemporalField) extract(part datePart) NullNumericField[int64] {
	return nullNumericField[int64]{nullField: nullField[int64]{expr: &extractExpr{operand: t.expr, part: part}, name: t.name}}
}
func (t nullTemporalField) Year() NullNumericField[int64]   { return t.extract(partYear) }
func (t nullTemporalField) Month() NullNumericField[int64]  { return t.extract(partMonth) }
func (t nullTemporalField) Day() NullNumericField[int64]    { return t.extract(partDay) }
func (t nullTemporalField) Hour() NullNumericField[int64]   { return t.extract(partHour) }
func (t nullTemporalField) Minute() NullNumericField[int64] { return t.extract(partMinute) }
func (t nullTemporalField) Second() NullNumericField[int64] { return t.extract(partSecond) }

func (t nullTemporalField) add(part datePart, count int) NullTemporalField {
	return nullTemporalField{nullField: nullField[time.Time]{expr: &dateAddExpr{operand: t.expr, part: part, count: count}, name: t.name}}
}
func (t nullTemporalField) AddYears(count int) NullTemporalField   { return t.add(partYear, count) }
func (t nullTemporalField) AddMonths(count int) NullTemporalField  { return t.add(partMonth, count) }
func (t nullTemporalField) AddDays(count int) NullTemporalField    { return t.add(partDay, count) }
func (t nullTemporalField) AddHours(count int) NullTemporalField   { return t.add(partHour, count) }
func (t nullTemporalField) AddMinutes(count int) NullTemporalField { return t.add(partMinute, count) }
func (t nullTemporalField) AddSeconds(count int) NullTemporalField { return t.add(partSecond, count) }
func (t nullTemporalField) CoalesceTemporal(fallback time.Time) TemporalField {
	return temporalField{field: field[time.Time]{expr: &funcNode{name: "COALESCE", args: []node{t.expr, bindOf(fallback)}}, name: "coalesce"}}
}
func (t nullTemporalField) AliasAs(alias string) NullTemporalField {
	return nullTemporalField{nullField: nullField[time.Time]{expr: &aliasNode{inner: t.expr, alias: alias}, name: alias}}
}

// NewNullTemporalField builds a qualified nullable temporal column field.
func NewNullTemporalField(base TableImpl, name string) NullTemporalField {
	return nullTemporalField{nullField: nullField[time.Time]{expr: newColumnNode(base, name), name: name}}
}

// NullJSONField is a nullable JSONField scanning into sql.Null[json.RawMessage].
type NullJSONField interface {
	NullField[json.RawMessage]
	GetAttribute(key string) NullJSONField
	GetAttributeAsText(key string) NullStringField
	GetElement(index int) NullJSONField
	GetElementAsText(index int) NullStringField
	Contains(doc json.RawMessage) Condition
	ContainedBy(doc json.RawMessage) Condition
	HasKey(key string) Condition
	HasAnyKey(keys ...string) Condition
	HasAllKeys(keys ...string) Condition
	ConcatJSON(doc json.RawMessage) NullJSONField
	DeleteKey(key string) NullJSONField
	ExtractPath(path ...string) NullJSONField
	ExtractPathText(path ...string) NullStringField
	CoalesceJSON(fallback json.RawMessage) JSONField
	AliasAs(alias string) NullJSONField
}

type nullJSONField struct {
	nullField[json.RawMessage]
}

func (j nullJSONField) access(accessor node, asText bool) node {
	return &jsonAccessExpr{operand: j.expr, accessor: accessor, asText: asText}
}
func (j nullJSONField) GetAttribute(key string) NullJSONField {
	return nullJSONField{nullField: nullField[json.RawMessage]{expr: j.access(bindOf(key), false), name: j.name}}
}
func (j nullJSONField) GetAttributeAsText(key string) NullStringField {
	return nullStringField{nullField: nullField[string]{expr: j.access(bindOf(key), true), name: j.name}}
}
func (j nullJSONField) GetElement(index int) NullJSONField {
	return nullJSONField{nullField: nullField[json.RawMessage]{expr: j.access(jsonElementIndex(index), false), name: j.name}}
}
func (j nullJSONField) GetElementAsText(index int) NullStringField {
	return nullStringField{nullField: nullField[string]{expr: j.access(jsonElementIndex(index), true), name: j.name}}
}
func (j nullJSONField) Contains(doc json.RawMessage) Condition {
	return newCondition(&jsonbOpNode{left: j.expr, op: "@>", right: jsonbBindNode(doc)})
}
func (j nullJSONField) ContainedBy(doc json.RawMessage) Condition {
	return newCondition(&jsonbOpNode{left: j.expr, op: "<@", right: jsonbBindNode(doc)})
}
func (j nullJSONField) HasKey(key string) Condition {
	return newCondition(&jsonbOpNode{left: j.expr, op: "?", right: bindOf(key)})
}
func (j nullJSONField) HasAnyKey(keys ...string) Condition {
	return newCondition(&jsonbOpNode{left: j.expr, op: "?|", right: &textArrayLiteralNode{vals: append([]string(nil), keys...)}})
}
func (j nullJSONField) HasAllKeys(keys ...string) Condition {
	return newCondition(&jsonbOpNode{left: j.expr, op: "?&", right: &textArrayLiteralNode{vals: append([]string(nil), keys...)}})
}
func (j nullJSONField) ConcatJSON(doc json.RawMessage) NullJSONField {
	return nullJSONField{nullField: nullField[json.RawMessage]{
		expr: &jsonbOpNode{left: j.expr, op: "||", right: jsonbBindNode(doc)},
		name: j.name,
	}}
}
func (j nullJSONField) DeleteKey(key string) NullJSONField {
	return nullJSONField{nullField: nullField[json.RawMessage]{
		expr: &jsonbOpNode{left: j.expr, op: "-", right: bindOf(key)},
		name: j.name,
	}}
}
func (j nullJSONField) ExtractPath(path ...string) NullJSONField {
	return nullJSONField{nullField: nullField[json.RawMessage]{
		expr: &jsonbOpNode{left: j.expr, op: "#>", right: &textArrayLiteralNode{vals: append([]string(nil), path...)}},
		name: j.name,
	}}
}
func (j nullJSONField) ExtractPathText(path ...string) NullStringField {
	return nullStringField{nullField: nullField[string]{
		expr: &jsonbOpNode{left: j.expr, op: "#>>", right: &textArrayLiteralNode{vals: append([]string(nil), path...)}},
		name: j.name,
	}}
}
func (j nullJSONField) CoalesceJSON(fallback json.RawMessage) JSONField {
	return jsonField{field: field[json.RawMessage]{expr: &funcNode{name: "COALESCE", args: []node{j.expr, bindOf(fallback)}}, name: "coalesce"}}
}
func (j nullJSONField) AliasAs(alias string) NullJSONField {
	return nullJSONField{nullField: nullField[json.RawMessage]{expr: &aliasNode{inner: j.expr, alias: alias}, name: alias}}
}

// NewNullJSONField builds a qualified nullable JSON or JSONB column field.
func NewNullJSONField(base TableImpl, name string) NullJSONField {
	return nullJSONField{nullField: nullField[json.RawMessage]{expr: newColumnNode(base, name), name: name}}
}
