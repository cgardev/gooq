package gooq

// setop.go implements the SQL set operations UNION, UNION ALL, INTERSECT, and
// EXCEPT over two SELECT queries of the same row type. Both operands render into
// the same builder so their bind arguments interleave in render order, which
// keeps positional placeholders numbered correctly under PostgreSQL.

// setOpStmt renders "left OP right" for a set operation. The operands are the
// SELECT statement nodes of the two combined queries, never re-rendered with a
// fresh builder.
type setOpStmt struct {
	op    string // "UNION", "UNION ALL", "INTERSECT", or "EXCEPT"
	left  node
	right node
	err   error
}

func (s *setOpStmt) clone() *setOpStmt {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

func setOpArmNeedsWrap(arm node) bool {
	switch a := arm.(type) {
	case *selectStmt:
		return len(a.orderBy) > 0 || a.limit != nil || a.offset != nil || a.lockMode != ""
	case *setOpStmt:
		return true
	default:
		return false
	}
}

func (s *setOpStmt) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	b.dialect.renderSetOpArm(b, s.left, setOpArmNeedsWrap(s.left))
	b.writeString(" ")
	b.writeString(s.op)
	b.writeString(" ")
	b.dialect.renderSetOpArm(b, s.right, setOpArmNeedsWrap(s.right))
}

// combineSetOp builds a new selectBuilder that renders the set operation between
// cloned snapshots of the receiver and the other query.
func (s *selectBuilder[R]) combineSetOp(op string, other SelectFinalStep[R]) SelectFinalStep[R] {
	if isNilNode(other) {
		return &selectBuilder[R]{
			setOp:   &setOpStmt{op: op, err: ErrNilOperand},
			scan:    s.scan,
			dialect: s.dialect,
		}
	}
	right, ok := other.(*selectBuilder[R])
	if !ok {
		return &selectBuilder[R]{
			setOp:   &setOpStmt{op: op, err: ErrNilOperand},
			scan:    s.scan,
			dialect: s.dialect,
		}
	}
	combined := &setOpStmt{op: op, left: s.clone().queryNode(), right: right.clone().queryNode()}
	return &selectBuilder[R]{
		setOp:   combined,
		scan:    s.scan,
		dialect: s.dialect,
	}
}

func (s *selectBuilder[R]) Union(other SelectFinalStep[R]) SelectFinalStep[R] {
	return s.combineSetOp("UNION", other)
}

func (s *selectBuilder[R]) UnionAll(other SelectFinalStep[R]) SelectFinalStep[R] {
	return s.combineSetOp("UNION ALL", other)
}

func (s *selectBuilder[R]) Intersect(other SelectFinalStep[R]) SelectFinalStep[R] {
	return s.combineSetOp("INTERSECT", other)
}

func (s *selectBuilder[R]) Except(other SelectFinalStep[R]) SelectFinalStep[R] {
	return s.combineSetOp("EXCEPT", other)
}
