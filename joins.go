package gooq

import "strings"

type semiAntiJoin struct {
	tbl  Table
	cond Condition
	anti bool
}

type semiAntiExistsNode struct {
	join semiAntiJoin
}

func (n *semiAntiExistsNode) render(b *builder) {
	if isNilTable(n.join.tbl) {
		b.setError(ErrNilTable)
		return
	}
	if isNilNode(n.join.cond) {
		b.setError(ErrNilOperand)
		return
	}
	if n.join.anti {
		b.writeString("NOT EXISTS (SELECT 1 FROM ")
	} else {
		b.writeString("EXISTS (SELECT 1 FROM ")
	}
	n.join.tbl.render(b)
	b.writeString(" WHERE ")
	n.join.cond.render(b)
	b.writeString(")")
}

func (s *selectStmt) effectiveWhere() node {
	var acc node
	for _, sa := range s.semiAnti {
		acc = combineBool(acc, "AND", newCondition(&semiAntiExistsNode{join: sa}))
	}
	if s.where != nil {
		acc = combineBool(acc, "AND", newCondition(s.where))
	}
	if s.seekCond != nil {
		acc = combineBool(acc, "AND", newCondition(s.seekCond))
	}
	return acc
}

// SelectSemiAntiOnStep requires an ON predicate for LeftSemiJoin or LeftAntiJoin.
type SelectSemiAntiOnStep[R any] struct {
	b    *selectBuilder[R]
	tbl  Table
	anti bool
}

// On supplies the correlation predicate for the pending semi or anti join,
// rendered as EXISTS / NOT EXISTS (SELECT 1 FROM tbl WHERE cond).
func (s SelectSemiAntiOnStep[R]) On(c Condition) SelectJoinStep[R] {
	if s.b == nil {
		return wrapJoin(nilSelectBuilder[R]())
	}
	cp := s.b.clone()
	if isNilTable(s.tbl) {
		cp.recordErr(ErrNilTable)
		return wrapJoin(cp)
	}
	if isNilNode(c) {
		cp.recordErr(ErrNilOperand)
		return wrapJoin(cp)
	}
	cp.stmt.semiAnti = append(cp.stmt.semiAnti, semiAntiJoin{tbl: s.tbl, cond: c, anti: s.anti})
	return wrapJoin(cp)
}

// DistinctOn marks the query as PostgreSQL SELECT DISTINCT ON (fields...). On
// SQLite rendering fails with ErrDistinctOnUnsupported.
func (s SelectFromStep[R]) DistinctOn(fields ...AnyField) SelectFromStep[R] {
	cp := s.builder().clone()
	if len(fields) == 0 {
		cp.recordErr(ErrNilOperand)
		return wrapFrom(cp)
	}
	for _, f := range fields {
		if isNilNode(f) {
			cp.recordErr(ErrNilOperand)
			return wrapFrom(cp)
		}
		cp.stmt.distinctOn = append(cp.stmt.distinctOn, f)
	}
	return wrapFrom(cp)
}

// FullJoin adds a FULL JOIN clause.
func (s SelectJoinStep[R]) FullJoin(t Table) SelectOnStep[R] {
	return wrapOn(s.builder().addJoin("FULL JOIN", t))
}

// CrossJoin adds a CROSS JOIN clause (requiring no ON predicate).
func (s SelectJoinStep[R]) CrossJoin(t Table) SelectJoinStep[R] {
	cp := s.builder().clone()
	if isNilTable(t) {
		cp.recordErr(ErrNilTable)
	}
	cp.stmt.joins = append(cp.stmt.joins, &joinClause{kind: "CROSS JOIN", tbl: t, noCond: true})
	return wrapJoin(cp)
}

// CrossJoinLateral adds a PostgreSQL CROSS JOIN LATERAL derived table. On
// SQLite rendering fails with ErrLateralUnsupported.
func (s SelectJoinStep[R]) CrossJoinLateral(d DerivedTable) SelectJoinStep[R] {
	cp := s.builder().clone()
	cp.stmt.joins = append(cp.stmt.joins, &joinClause{kind: "CROSS JOIN", tbl: d, noCond: true, lateral: true})
	return wrapJoin(cp)
}

// InnerJoinLateral adds a PostgreSQL INNER JOIN LATERAL derived table requiring
// an ON predicate. On SQLite rendering fails with ErrLateralUnsupported.
func (s SelectJoinStep[R]) InnerJoinLateral(d DerivedTable) SelectOnStep[R] {
	cp := s.builder().clone()
	cp.stmt.joins = append(cp.stmt.joins, &joinClause{kind: "INNER JOIN", tbl: d, lateral: true})
	cp.hasPending = true
	return wrapOn(cp)
}

// LeftJoinLateral adds a PostgreSQL LEFT JOIN LATERAL derived table requiring
// an ON predicate. On SQLite rendering fails with ErrLateralUnsupported.
func (s SelectJoinStep[R]) LeftJoinLateral(d DerivedTable) SelectOnStep[R] {
	cp := s.builder().clone()
	cp.stmt.joins = append(cp.stmt.joins, &joinClause{kind: "LEFT JOIN", tbl: d, lateral: true})
	cp.hasPending = true
	return wrapOn(cp)
}

// LeftSemiJoin filters rows of the outer query to those with at least one
// matching row in t (rendered portably as WHERE EXISTS (SELECT 1 FROM t WHERE ...)).
func (s SelectJoinStep[R]) LeftSemiJoin(t Table) SelectSemiAntiOnStep[R] {
	return SelectSemiAntiOnStep[R]{b: s.builder(), tbl: t, anti: false}
}

// LeftAntiJoin filters rows of the outer query to those with no matching row in
// t (rendered portably as WHERE NOT EXISTS (SELECT 1 FROM t WHERE ...)).
func (s SelectJoinStep[R]) LeftAntiJoin(t Table) SelectSemiAntiOnStep[R] {
	return SelectSemiAntiOnStep[R]{b: s.builder(), tbl: t, anti: true}
}

// Using supplies a JOIN ... USING (col1, col2, ...) column list for the pending
// JOIN.
func (s SelectOnStep[R]) Using(fields ...AnyField) SelectJoinStep[R] {
	if s.b == nil {
		return wrapJoin(nilSelectBuilder[R]())
	}
	cp := s.b.clone()
	if len(fields) == 0 {
		cp.recordErr(ErrNilOperand)
		return wrapJoin(cp)
	}
	cols := make([]string, 0, len(fields))
	for _, f := range fields {
		if isNilNode(f) || strings.TrimSpace(f.Name()) == "" {
			cp.recordErr(ErrNilOperand)
			return wrapJoin(cp)
		}
		cols = append(cols, f.Name())
	}
	if cp.hasPending && len(cp.stmt.joins) > 0 {
		cp.stmt.joins[len(cp.stmt.joins)-1].usingCols = cols
		cp.hasPending = false
	}
	return wrapJoin(cp)
}

type tableQualInfo struct {
	qualifier string
	aliased   bool
}

func resolveTableQual(n node) (tableName string, info tableQualInfo) {
	if t, ok := n.(Table); ok {
		tableName = t.TableName()
	}
	switch x := n.(type) {
	case interface{ Qualifier() string }:
		q := x.Qualifier()
		info = tableQualInfo{qualifier: q, aliased: q != tableName}
	default:
		info = tableQualInfo{qualifier: tableName}
	}
	if _, isCTE := n.(CTE); isCTE {
		info.aliased = true
	}
	if _, isDerived := n.(DerivedTable); isDerived {
		info.aliased = true
	}
	return tableName, info
}

func findPrevTableByName(prev []node, target string) (tableQualInfo, bool) {
	for i := len(prev) - 1; i >= 0; i-- {
		name, info := resolveTableQual(prev[i])
		if name == target {
			return info, true
		}
	}
	return tableQualInfo{}, false
}

func (s *selectBuilder[R]) onKey(fk ForeignKeyMeta) *selectBuilder[R] {
	cp := s.clone()
	if len(fk.Columns) == 0 || len(fk.Columns) != len(fk.RefColumns) || strings.TrimSpace(fk.RefTable) == "" {
		cp.recordErr(ErrInvalidForeignKey)
		return cp
	}
	if !cp.hasPending || len(cp.stmt.joins) == 0 {
		cp.recordErr(ErrNilOperand)
		return cp
	}
	pending := cp.stmt.joins[len(cp.stmt.joins)-1]
	prev := make([]node, 0, len(cp.stmt.joins))
	if cp.stmt.from != nil {
		prev = append(prev, cp.stmt.from)
	}
	for i := 0; i < len(cp.stmt.joins)-1; i++ {
		prev = append(prev, cp.stmt.joins[i].tbl)
	}
	pendingName, pendingInfo := resolveTableQual(pending.tbl)
	var localInfo, refInfo tableQualInfo
	if pendingName == fk.RefTable {
		refInfo = pendingInfo
		if len(prev) > 0 {
			_, localInfo = resolveTableQual(prev[len(prev)-1])
		}
	} else {
		localInfo = pendingInfo
		if found, ok := findPrevTableByName(prev, fk.RefTable); ok {
			refInfo = found
		} else {
			refInfo = tableQualInfo{qualifier: fk.RefTable}
		}
	}

	var cond node
	for i := range fk.Columns {
		left := &columnNode{qualifier: localInfo.qualifier, name: fk.Columns[i], aliased: localInfo.aliased}
		right := &columnNode{qualifier: refInfo.qualifier, name: fk.RefColumns[i], aliased: refInfo.aliased}
		eq := newCondition(&binaryPredicate{left: left, op: "=", right: right})
		cond = combineBool(cond, "AND", eq)
	}
	pending.on = cond
	cp.hasPending = false
	return cp
}

// OnKey completes the pending JOIN using generated ForeignKeyMeta, matching
// local and referenced columns (including aliased tables and composite keys).
func (s SelectOnStep[R]) OnKey(fk ForeignKeyMeta) SelectJoinStep[R] {
	if s.b == nil {
		return wrapJoin(nilSelectBuilder[R]())
	}
	return wrapJoin(s.b.onKey(fk))
}
