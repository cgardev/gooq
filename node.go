package gooq

import "reflect"

// isNilInterface reports whether an interface value is nil or holds a typed-nil
// pointer so builder boundaries record a clean error instead of panicking.
func isNilInterface(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}

func isNilNode(n node) bool   { return isNilInterface(n) }
func isNilTable(t Table) bool { return isNilInterface(t) }

// combineBool joins an existing predicate with c under op ("AND" or "OR").
func combineBool(existing node, op string, c Condition) node {
	if isNilNode(c) {
		return existing
	}
	if existing == nil {
		return c
	}
	return &boolPredicate{op: op, parts: []node{existing, c}}
}

// node is the sealed contract every element of the abstract syntax tree
// satisfies. Because render is unexported, only types declared inside this
// package can satisfy interfaces that embed node. This seals the public
// Field, Condition, Table, OrderField, AnyField, and Assignment interfaces:
// callers may use them but cannot provide their own implementations.
type node interface {
	// render writes this element's SQL fragment into the builder, appending any
	// bind arguments in left-to-right order.
	render(b *builder)
}

// renderList renders a comma-separated list of nodes into the builder.
func renderList(b *builder, nodes []node) {
	for i, n := range nodes {
		if isNilNode(n) {
			b.setError(ErrNilOperand)
			return
		}
		if i > 0 {
			b.writeString(", ")
		}
		n.render(b)
	}
}
