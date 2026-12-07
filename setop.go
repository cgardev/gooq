package gooq

// setOpStmt renders "left OP right" for a set operation, followed by any
// compound-level ORDER BY, LIMIT, or OFFSET clauses.
type setOpStmt struct {
	with    *withClause
	op      string
	left    node
	right   node
	orderBy []node
	limit   *int64
	offset  *int64
	err     error
}

func (s *setOpStmt) clone() *setOpStmt {
	if s == nil {
		return nil
	}
	cp := *s
	cp.with = s.with.clone()
	cp.orderBy = append([]node(nil), s.orderBy...)
	return &cp
}

func setOpArmNeedsWrap(arm node) bool {
	switch a := arm.(type) {
	case *selectStmt:
		return a.with != nil || len(a.orderBy) > 0 || a.limit != nil || a.offset != nil || a.lockMode != ""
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
	if s.with != nil {
		s.with.render(b)
	}
	b.dialect.renderSetOpArm(b, s.left, setOpArmNeedsWrap(s.left))
	b.writeString(" ")
	b.writeString(s.op)
	b.writeString(" ")
	b.dialect.renderSetOpArm(b, s.right, setOpArmNeedsWrap(s.right))
	if len(s.orderBy) > 0 {
		prev := b.unqualifiedCols
		b.unqualifiedCols = true
		b.writeString(" ORDER BY ")
		renderList(b, s.orderBy)
		b.unqualifiedCols = prev
	}
	b.dialect.renderLimit(b, s.limit, s.offset)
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
		setOp:           combined,
		scan:            s.scan,
		dialect:         s.dialect,
		dialectExplicit: s.dialectExplicit,
	}
}
