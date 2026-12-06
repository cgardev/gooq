package gooq

// Assignment is a "column = value" pair used by UPDATE ... SET, by INSERT upsert
// update actions, and by INSERT ... SET.
type Assignment interface {
	node
	assignment()
}

// assignmentNode renders "column = value" with the column unqualified, which is
// the correct form inside SET and conflict-update clauses.
type assignmentNode struct {
	column string
	val    node
}

func (a *assignmentNode) render(b *builder) {
	if isNilNode(a.val) {
		b.setError(ErrInvalidAssignment)
		return
	}
	b.writeIdentifier(a.column)
	b.writeString(" = ")
	a.val.render(b)
}

func (a *assignmentNode) assignment() {}

// defaultExprNode renders SQL DEFAULT on dialects that allow DEFAULT as a
// column value expression (PostgreSQL) and records ErrDefaultExprUnsupported on
// SQLite.
type defaultExprNode struct{}

func (defaultExprNode) render(b *builder) {
	if !b.dialect.supportsDefaultExpr() {
		b.setError(ErrDefaultExprUnsupported)
		return
	}
	b.writeString("DEFAULT")
}

// SetToExcluded builds an upsert assignment that sets a column to the value the
// conflicting INSERT attempted to write (EXCLUDED.col in PostgreSQL and
// excluded.col in SQLite).
func SetToExcluded(f AnyField) Assignment {
	if isNilNode(f) {
		return &assignmentNode{val: &errNode{err: ErrNilOperand}}
	}
	return &assignmentNode{column: f.Name(), val: &excludedNode{column: f.Name()}}
}
