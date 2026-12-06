package gooq

// setOpStmt renders "left OP right" for a set operation, followed by any
// compound-level ORDER BY, LIMIT, OFFSET, or locking clauses.
type setOpStmt struct {
	op         string
	left       node
	right      node
	orderBy    []node
	limit      *int64
	offset     *int64
	lockMode   string
	skipLocked bool
	err        error
}

func (s *setOpStmt) clone() *setOpStmt {
	if s == nil {
		return nil
	}
	cp := *s
	cp.orderBy = append([]node(nil), s.orderBy...)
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
	if (s.op == "INTERSECT ALL" || s.op == "EXCEPT ALL") && !b.dialect.supportsSetOpAll() {
		b.setError(ErrSetOpUnsupported)
		return
	}
	b.dialect.renderSetOpArm(b, s.left, setOpArmNeedsWrap(s.left))
	b.writeString(" ")
	b.writeString(s.op)
	b.writeString(" ")
	b.dialect.renderSetOpArm(b, s.right, setOpArmNeedsWrap(s.right))
	renderQueryTail(b, s.orderBy, s.limit, s.offset, s.lockMode, s.skipLocked)
}

func (s *selectBuilder[R]) combineSetOp(op string, other SelectQuery[R]) *selectBuilder[R] {
	if isNilNode(other) {
		return &selectBuilder[R]{
			setOp:   &setOpStmt{op: op, err: ErrNilOperand},
			scan:    s.scan,
			dialect: s.dialect,
		}
	}
	right := other.selectCore()
	if right == nil {
		return &selectBuilder[R]{
			setOp:   &setOpStmt{op: op, err: ErrNilOperand},
			scan:    s.scan,
			dialect: s.dialect,
		}
	}
	combined := &setOpStmt{
		op:    op,
		left:  s.clone().queryNode(),
		right: right.clone().queryNode(),
	}
	return &selectBuilder[R]{
		setOp:   combined,
		scan:    s.scan,
		dialect: s.dialect,
	}
}
