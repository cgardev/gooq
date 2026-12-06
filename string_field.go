package gooq

import "strings"

// StringField is a Field[string] augmented with pattern-matching predicates and
// text expressions that only make sense for text columns.
type StringField interface {
	Field[string]
	Like(pattern string) Condition
	NotLike(pattern string) Condition
	// ILike performs a case-insensitive match. It maps to ILIKE on PostgreSQL
	// and to a plain LIKE on SQLite, whose LIKE is already case-insensitive for
	// ASCII text.
	ILike(pattern string) Condition

	// Contains matches rows whose value contains the given text anywhere. The
	// text is matched literally: LIKE wildcard characters occurring in it are
	// escaped before the pattern binds.
	Contains(text string) Condition
	// StartsWith matches rows whose value begins with the given text, matched
	// literally as in Contains.
	StartsWith(text string) Condition
	// EndsWith matches rows whose value ends with the given text, matched
	// literally as in Contains.
	EndsWith(text string) Condition

	// Concat returns a field that concatenates this field with the given parts
	// using the SQL "||" operator. String literals are bound as arguments,
	// while StringField and Field[string] operands render as their column or
	// expression.
	Concat(others ...any) Field[string]

	// Substring returns the portion of the value that starts at the one-based
	// start position and spans length characters, rendering SUBSTR(expr, start,
	// length) on both dialects.
	Substring(start, length int) Field[string]
	// SubstringFrom returns the portion of the value from the one-based start
	// position through the end, rendering SUBSTR(expr, start) on both dialects.
	SubstringFrom(start int) Field[string]
	// Replace returns the value with every occurrence of the search text
	// replaced by the replacement text, rendering REPLACE(expr, search,
	// replacement) on both dialects.
	Replace(search, replacement string) Field[string]
	// Position returns the one-based position of the first occurrence of the
	// given text within the value, or zero when the text does not occur. It
	// renders STRPOS on PostgreSQL and INSTR on SQLite.
	Position(text string) Field[int64]
}

// stringField is the concrete StringField.
type stringField struct {
	field[string]
}

func (s stringField) Like(pattern string) Condition {
	return newCondition(&likePredicate{operand: s.expr, op: "LIKE", pattern: bindOf(pattern)})
}

func (s stringField) NotLike(pattern string) Condition {
	return newCondition(&likePredicate{operand: s.expr, op: "NOT LIKE", pattern: bindOf(pattern)})
}

func (s stringField) ILike(pattern string) Condition {
	return newCondition(&ilikePredicate{operand: s.expr, pattern: bindOf(pattern)})
}

// escapeLikeText escapes the LIKE wildcard characters and the escape character
// itself within literal text, so the text matches itself when spliced into a
// LIKE pattern rendered with ESCAPE '\'.
func escapeLikeText(text string) string {
	replacer := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
	return replacer.Replace(text)
}

// likeEscaped builds a LIKE predicate whose pattern binds as an argument and is
// matched with ESCAPE '\', backing the literal-text predicates Contains,
// StartsWith, and EndsWith.
func (s stringField) likeEscaped(pattern string) Condition {
	return newCondition(&likeEscapedPredicate{operand: s.expr, pattern: bindOf(pattern)})
}

func (s stringField) Contains(text string) Condition {
	return s.likeEscaped("%" + escapeLikeText(text) + "%")
}

func (s stringField) StartsWith(text string) Condition {
	return s.likeEscaped(escapeLikeText(text) + "%")
}

func (s stringField) EndsWith(text string) Condition {
	return s.likeEscaped("%" + escapeLikeText(text))
}

func (s stringField) Concat(others ...any) Field[string] {
	parts := make([]node, 0, len(others)+1)
	parts = append(parts, s.expr)
	for _, o := range others {
		parts = append(parts, exprOf(o))
	}
	return field[string]{expr: &concatExpr{parts: parts}, name: s.name}
}

func (s stringField) Substring(start, length int) Field[string] {
	// SUBSTR declares integer positions on PostgreSQL; binding int32 lets the
	// driver declare a type PostgreSQL accepts without an explicit cast.
	args := []node{s.expr, bindOf(int32(start)), bindOf(int32(length))}
	return field[string]{expr: &funcNode{name: "SUBSTR", args: args}, name: s.name}
}

func (s stringField) SubstringFrom(start int) Field[string] {
	args := []node{s.expr, bindOf(int32(start))}
	return field[string]{expr: &funcNode{name: "SUBSTR", args: args}, name: s.name}
}

func (s stringField) Replace(search, replacement string) Field[string] {
	args := []node{s.expr, bindOf(search), bindOf(replacement)}
	return field[string]{expr: &funcNode{name: "REPLACE", args: args}, name: s.name}
}

func (s stringField) Position(text string) Field[int64] {
	return field[int64]{expr: &positionExpr{operand: s.expr, text: bindOf(text)}, name: s.name}
}

// Concat returns a field that concatenates the given parts using the SQL "||"
// operator. String literals are bound as arguments, while StringField and
// Field[string] operands render as their column or expression. Both PostgreSQL
// and SQLite support the "||" operator.
func Concat(parts ...any) Field[string] {
	nodes := make([]node, len(parts))
	for i, p := range parts {
		nodes[i] = exprOf(p)
	}
	return field[string]{expr: &concatExpr{parts: nodes}}
}

// NewStringField builds a qualified text column field.
func NewStringField(base TableImpl, name string) StringField {
	return stringField{field: field[string]{expr: &columnNode{qualifier: base.Qualifier(), name: name}, name: name}}
}

// ilikePredicate renders a case-insensitive LIKE, choosing ILIKE on PostgreSQL
// and LIKE elsewhere.
type ilikePredicate struct {
	operand node
	pattern node
}

func (p *ilikePredicate) render(b *builder) {
	op := "LIKE"
	if b.dialect.Name() == "postgres" {
		op = "ILIKE"
	}
	p.operand.render(b)
	b.writeString(" ")
	b.writeString(op)
	b.writeString(" ")
	p.pattern.render(b)
}

// likeEscapedPredicate renders "operand LIKE pattern ESCAPE '\'". The explicit
// escape clause gives the backslash the same escaping meaning on both
// PostgreSQL and SQLite, so patterns built from escaped literal text match that
// text exactly.
type likeEscapedPredicate struct {
	operand node
	pattern node
}

func (p *likeEscapedPredicate) render(b *builder) {
	p.operand.render(b)
	b.writeString(" LIKE ")
	p.pattern.render(b)
	if b.dialect.Name() == "postgres" {
		// E'\\' guarantees a single literal backslash under both
		// standard_conforming_strings=on and standard_conforming_strings=off.
		b.writeString(" ESCAPE E'\\\\'")
		return
	}
	b.writeString(" ESCAPE '\\'")
}

// positionExpr renders the one-based position of a text within the operand,
// choosing STRPOS(operand, text) on PostgreSQL and INSTR(operand, text)
// elsewhere. Both return zero when the text does not occur.
type positionExpr struct {
	operand node
	text    node
}

func (p *positionExpr) render(b *builder) {
	if b.dialect.Name() == "postgres" {
		b.writeString("STRPOS(")
	} else {
		b.writeString("INSTR(")
	}
	p.operand.render(b)
	b.writeString(", ")
	p.text.render(b)
	b.writeString(")")
}

// NumericField is a Field[T] augmented with arithmetic operators that produce
// new expression fields. Each operator has a value-taking form that binds its
// argument and a field-taking form (suffixed "Field") that renders the other
// field or expression as an identifier instead of binding a value.
type NumericField[T any] interface {
	Field[T]
	Add(v T) Field[T]
	Sub(v T) Field[T]
	Mul(v T) Field[T]
	Div(v T) Field[T]
	ModVal(v T) Field[T]

	AddField(other Field[T]) Field[T]
	SubField(other Field[T]) Field[T]
	MulField(other Field[T]) Field[T]
	DivField(other Field[T]) Field[T]
	ModField(other Field[T]) Field[T]

	// Neg returns a field that negates this expression, rendering "-(expr)".
	Neg() Field[T]
}

// numericField is the concrete NumericField.
type numericField[T any] struct {
	field[T]
}

func (n numericField[T]) arith(op string, v T) Field[T] {
	return field[T]{expr: &arithExpr{left: n.expr, op: op, right: bindOf(v)}, name: n.name}
}

// arithField builds an arithmetic expression whose right operand is another
// field's expression node, so the rendered SQL references the other column or
// expression directly instead of binding a value.
func (n numericField[T]) arithField(op string, other Field[T]) Field[T] {
	return field[T]{expr: &arithExpr{left: n.expr, op: op, right: exprOf(other)}, name: n.name}
}

func (n numericField[T]) Add(v T) Field[T]    { return n.arith("+", v) }
func (n numericField[T]) Sub(v T) Field[T]    { return n.arith("-", v) }
func (n numericField[T]) Mul(v T) Field[T]    { return n.arith("*", v) }
func (n numericField[T]) Div(v T) Field[T]    { return n.arith("/", v) }
func (n numericField[T]) ModVal(v T) Field[T] { return n.arith("%", v) }

func (n numericField[T]) AddField(other Field[T]) Field[T] { return n.arithField("+", other) }
func (n numericField[T]) SubField(other Field[T]) Field[T] { return n.arithField("-", other) }
func (n numericField[T]) MulField(other Field[T]) Field[T] { return n.arithField("*", other) }
func (n numericField[T]) DivField(other Field[T]) Field[T] { return n.arithField("/", other) }
func (n numericField[T]) ModField(other Field[T]) Field[T] { return n.arithField("%", other) }

func (n numericField[T]) Neg() Field[T] {
	return field[T]{expr: &negExpr{operand: n.expr}, name: n.name}
}

// NewNumericField builds a qualified numeric column field.
func NewNumericField[T any](base TableImpl, name string) NumericField[T] {
	return numericField[T]{field: field[T]{expr: &columnNode{qualifier: base.Qualifier(), name: name}, name: name}}
}
