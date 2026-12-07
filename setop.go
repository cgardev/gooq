package gooq

// setOpStmt renders "left OP right" for a set operation, followed by any
// compound-level ORDER BY, LIMIT, or OFFSET clauses.
type setOpStmt struct {
	with       *withClause
	op         string
	left       node
	right      node
	orderBy    []node
	limit      *int64
	limitNode  node
	offset     *int64
	offsetNode node
	withTies   bool
	err        error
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
		return a.with != nil || len(a.orderBy) > 0 || a.limit != nil || a.limitNode != nil || a.offset != nil || a.offsetNode != nil || a.withTies || a.lockMode != ""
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
	renderPagination(b, s.limit, s.limitNode, s.offset, s.offsetNode, s.withTies, len(s.orderBy) > 0)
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
	leftCopy := s.clone()
	var hoistedWith *withClause
	if leftCopy.setOp != nil && leftCopy.setOp.with != nil {
		hoistedWith = leftCopy.setOp.with
		leftCopy.setOp.with = nil
	} else if leftCopy.stmt != nil && leftCopy.stmt.with != nil {
		hoistedWith = leftCopy.stmt.with
		leftCopy.stmt.with = nil
	}
	combined := &setOpStmt{
		with:  hoistedWith,
		op:    op,
		left:  leftCopy.queryNode(),
		right: right.clone().queryNode(),
	}
	return &selectBuilder[R]{
		setOp:           combined,
		scan:            s.scan,
		dialect:         s.dialect,
		dialectExplicit: s.dialectExplicit,
	}
}
