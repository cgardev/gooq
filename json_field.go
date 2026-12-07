package gooq

import "encoding/json"

// JSONField is a Field[json.RawMessage] augmented with the document access
// operators that only make sense for JSON and JSONB columns. It is the Go
// counterpart of jOOQ's JSON and JSONB fields with the jsonbGetAttribute and
// jsonbGetElement operator families.
//
// The operators render as the SQL "->" and "->>" operators, which PostgreSQL
// supports for json and jsonb and SQLite supports natively since version
// 3.38. The accessed key or index binds as an argument.
//
// On PostgreSQL a "->" result scans back into json.RawMessage directly. On
// SQLite the driver returns the result as text, which database/sql does not
// convert into the named json.RawMessage type; project a document result
// through Cast[string](field, "TEXT") there, or use the AsText accessors.
type JSONField interface {
	Field[json.RawMessage]

	// GetAttribute returns the value of the named object attribute as a JSON
	// document, rendering "expr -> key". The result is itself a JSONField, so
	// nested documents can be traversed by chaining.
	GetAttribute(key string) JSONField

	// GetAttributeAsText returns the value of the named object attribute as
	// text, rendering "expr ->> key". A JSON string loses its surrounding
	// quotes; any other value renders in its JSON representation.
	GetAttributeAsText(key string) StringField

	// GetElement returns the array element at the given zero-based index as a
	// JSON document, rendering "expr -> index". The result is itself a
	// JSONField, so nested documents can be traversed by chaining.
	GetElement(index int) JSONField

	// GetElementAsText returns the array element at the given zero-based index
	// as text, rendering "expr ->> index".
	GetElementAsText(index int) StringField

	// PostgreSQL JSONB operators (returning ErrJSONBOpUnsupported on SQLite).
	Contains(doc json.RawMessage) Condition
	ContainedBy(doc json.RawMessage) Condition
	HasKey(key string) Condition
	HasAnyKey(keys ...string) Condition
	HasAllKeys(keys ...string) Condition
	ConcatJSON(doc json.RawMessage) JSONField
	DeleteKey(key string) JSONField
	ExtractPath(path ...string) JSONField
	ExtractPathText(path ...string) StringField

	AliasAs(alias string) JSONField
}

// jsonField is the concrete JSONField.
type jsonField struct {
	field[json.RawMessage]
}

// jsonAccessExpr renders a parenthesized JSON access "(operand -> accessor)" or
// "(operand ->> accessor)", with the accessor bound as an argument.
type jsonAccessExpr struct {
	operand  node
	accessor node
	asText   bool
}

func (e *jsonAccessExpr) render(b *builder) {
	b.writeString("(")
	e.operand.render(b)
	if e.asText {
		b.writeString(" ->> ")
	} else {
		b.writeString(" -> ")
	}
	e.accessor.render(b)
	b.writeString(")")
}

// jsonElementIndex wraps an array index as a bind value cast to INTEGER in the
// SQL. The explicit cast is required on PostgreSQL: the "->" and "->>"
// operators are overloaded on text and integer, and the server resolves an
// untyped placeholder to the text overload, which would select an object
// attribute instead of an array element.
func jsonElementIndex(index int) node {
	return &castNode{inner: bindOf(int32(index)), sqlType: "INTEGER"}
}

func (j jsonField) access(accessor node, asText bool) node {
	return &jsonAccessExpr{operand: j.expr, accessor: accessor, asText: asText}
}

func (j jsonField) GetAttribute(key string) JSONField {
	return jsonField{field: field[json.RawMessage]{expr: j.access(bindOf(key), false), name: j.name}}
}

func (j jsonField) GetAttributeAsText(key string) StringField {
	return stringField{field: field[string]{expr: j.access(bindOf(key), true), name: j.name}}
}

func (j jsonField) GetElement(index int) JSONField {
	return jsonField{field: field[json.RawMessage]{expr: j.access(jsonElementIndex(index), false), name: j.name}}
}

func (j jsonField) GetElementAsText(index int) StringField {
	return stringField{field: field[string]{expr: j.access(jsonElementIndex(index), true), name: j.name}}
}

func (j jsonField) Contains(doc json.RawMessage) Condition {
	return newCondition(&jsonbOpNode{left: j.expr, op: "@>", right: jsonbBindNode(doc)})
}

func (j jsonField) ContainedBy(doc json.RawMessage) Condition {
	return newCondition(&jsonbOpNode{left: j.expr, op: "<@", right: jsonbBindNode(doc)})
}

func (j jsonField) HasKey(key string) Condition {
	return newCondition(&jsonbOpNode{left: j.expr, op: "?", right: bindOf(key)})
}

func (j jsonField) HasAnyKey(keys ...string) Condition {
	return newCondition(&jsonbOpNode{left: j.expr, op: "?|", right: &textArrayLiteralNode{vals: append([]string(nil), keys...)}})
}

func (j jsonField) HasAllKeys(keys ...string) Condition {
	return newCondition(&jsonbOpNode{left: j.expr, op: "?&", right: &textArrayLiteralNode{vals: append([]string(nil), keys...)}})
}

func (j jsonField) ConcatJSON(doc json.RawMessage) JSONField {
	return jsonField{field: field[json.RawMessage]{
		expr: &jsonbOpNode{left: j.expr, op: "||", right: jsonbBindNode(doc)},
		name: j.name,
	}}
}

func (j jsonField) DeleteKey(key string) JSONField {
	return jsonField{field: field[json.RawMessage]{
		expr: &jsonbOpNode{left: j.expr, op: "-", right: bindOf(key)},
		name: j.name,
	}}
}

func (j jsonField) ExtractPath(path ...string) JSONField {
	return jsonField{field: field[json.RawMessage]{
		expr: &jsonbOpNode{left: j.expr, op: "#>", right: &textArrayLiteralNode{vals: append([]string(nil), path...)}},
		name: j.name,
	}}
}

func (j jsonField) ExtractPathText(path ...string) StringField {
	return stringField{field: field[string]{
		expr: &jsonbOpNode{left: j.expr, op: "#>>", right: &textArrayLiteralNode{vals: append([]string(nil), path...)}},
		name: j.name,
	}}
}

func (j jsonField) AliasAs(alias string) JSONField {
	return jsonField{field: field[json.RawMessage]{expr: &aliasNode{inner: j.expr, alias: alias}, name: alias}}
}

type jsonbOpNode struct {
	left  node
	op    string
	right node
}

func (n *jsonbOpNode) render(b *builder) {
	if b.dialect.Name() == "sqlite" {
		b.setError(ErrJSONBOpUnsupported)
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

func jsonbBindNode(doc json.RawMessage) node {
	if doc == nil {
		return &castNode{inner: bindOf(any(nil)), sqlType: "JSONB"}
	}
	return &castNode{inner: bindOf(string(doc)), sqlType: "JSONB"}
}

type textArrayLiteralNode struct {
	vals []string
}

func (n *textArrayLiteralNode) render(b *builder) {
	if len(n.vals) == 0 {
		b.writeString("ARRAY[]::text[]")
		return
	}
	b.writeString("ARRAY[")
	for i, v := range n.vals {
		if i > 0 {
			b.writeString(", ")
		}
		b.bind(v)
	}
	b.writeString("]::text[]")
}

// NewJSONField builds a qualified JSON or JSONB column field.
func NewJSONField(base TableImpl, name string) JSONField {
	return jsonField{field: field[json.RawMessage]{expr: newColumnNode(base, name), name: name}}
}
