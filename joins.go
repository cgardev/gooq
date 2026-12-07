package gooq

import (
	"strconv"
	"strings"
)

const (
	joinKindSemi = "SEMI"
	joinKindAnti = "ANTI"
)

type semiAntiExistsNode struct {
	tbl  Table
	cond Condition
	anti bool
}

func (n *semiAntiExistsNode) render(b *builder) {
	if isNilTable(n.tbl) {
		b.setError(ErrNilTable)
		return
	}
	if isNilNode(n.cond) {
		b.setError(ErrNilOperand)
		return
	}
	if n.anti {
		b.writeString("NOT EXISTS (SELECT 1 FROM ")
	} else {
		b.writeString("EXISTS (SELECT 1 FROM ")
	}
	n.tbl.render(b)
	b.writeString(" WHERE ")
	n.cond.render(b)
	b.writeString(")")
}

func isSemiAntiJoin(j *joinClause) bool {
	return j != nil && (j.kind == joinKindSemi || j.kind == joinKindAnti)
}

func hasRightOrFullJoinAfter(joins []*joinClause, idx int) bool {
	for i := idx + 1; i < len(joins); i++ {
		if joins[i].kind == "RIGHT JOIN" || joins[i].kind == "FULL JOIN" {
			return true
		}
	}
	return false
}

func renderFromAndJoins(b *builder, from node, joins []*joinClause) (whereSemi []node) {
	var fromSemi []node
	sawNormalJoin := false
	inlineJoins := make([]*joinClause, 0, len(joins))

	for i, j := range joins {
		if !isSemiAntiJoin(j) {
			sawNormalJoin = true
			inlineJoins = append(inlineJoins, j)
			continue
		}
		existsNode := &semiAntiExistsNode{tbl: j.tbl.(Table), cond: newCondition(j.on), anti: j.kind == joinKindAnti}
		if !hasRightOrFullJoinAfter(joins, i) {
			whereSemi = append(whereSemi, existsNode)
			continue
		}
		if !sawNormalJoin && from != nil {
			fromSemi = append(fromSemi, existsNode)
			continue
		}
		inlineJoins = append(inlineJoins, j)
	}

	if from != nil {
		b.writeString(" FROM ")
		if len(fromSemi) > 0 {
			renderFromWithSemiFilter(b, from, fromSemi)
		} else {
			from.render(b)
		}
	}

	sjIdx := 0
	for _, j := range inlineJoins {
		if isSemiAntiJoin(j) {
			existsNode := &semiAntiExistsNode{tbl: j.tbl.(Table), cond: newCondition(j.on), anti: j.kind == joinKindAnti}
			b.writeString(" INNER JOIN (SELECT 1) AS ")
			b.writeIdentifier("__gooq_sj_" + strconv.Itoa(sjIdx))
			b.writeString(" ON ")
			existsNode.render(b)
			sjIdx++
			continue
		}
		j.render(b)
	}
	return whereSemi
}

func renderFromWithSemiFilter(b *builder, from node, preds []node) {
	_, info := resolveTableQual(from)
	alias := info.qualifier
	if !info.aliased {
		alias = b.mapQualifier(alias)
	}
	b.writeString("(SELECT * FROM ")
	from.render(b)
	b.writeString(" WHERE ")
	var acc node
	for _, p := range preds {
		acc = combineBool(acc, "AND", newCondition(p))
	}
	acc.render(b)
	b.writeString(") AS ")
	b.writeIdentifier(alias)
}

// SelectSemiAntiOnStep requires an ON predicate for LeftSemiJoin or LeftAntiJoin.
type SelectSemiAntiOnStep[R any] struct {
	b    *selectBuilder[R]
	tbl  Table
	anti bool
}

// On supplies the correlation predicate for the pending semi or anti join.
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
	kind := joinKindSemi
	if s.anti {
		kind = joinKindAnti
	}
	cp.stmt.joins = append(cp.stmt.joins, &joinClause{kind: kind, tbl: s.tbl, on: c})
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
	if isNilNode(n) {
		return "", tableQualInfo{}
	}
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

func findPrevTableByName(prev []node, target string) (tableQualInfo, int) {
	var found tableQualInfo
	count := 0
	for _, p := range prev {
		name, info := resolveTableQual(p)
		if name == target {
			found = info
			count++
		}
	}
	return found, count
}

func resolveOnKeyParties(prev []node, pendingNode node, fk ForeignKeyMeta) (localInfo, refInfo tableQualInfo, ok bool) {
	pendingName, pendingInfo := resolveTableQual(pendingNode)
	if pendingName == fk.RefTable {
		refInfo = pendingInfo
		if fk.Table != "" {
			found, count := findPrevTableByName(prev, fk.Table)
			if count != 1 {
				return tableQualInfo{}, tableQualInfo{}, false
			}
			return found, refInfo, true
		}
		if len(prev) != 1 {
			return tableQualInfo{}, tableQualInfo{}, false
		}
		_, localInfo = resolveTableQual(prev[0])
		return localInfo, refInfo, true
	}
	if fk.Table != "" && pendingName != fk.Table {
		return tableQualInfo{}, tableQualInfo{}, false
	}
	found, count := findPrevTableByName(prev, fk.RefTable)
	if count != 1 {
		return tableQualInfo{}, tableQualInfo{}, false
	}
	return pendingInfo, found, true
}

func (s *selectBuilder[R]) onKey(fk ForeignKeyMeta) *selectBuilder[R] {
	cp := s.clone()
	if cp.stmt.err != nil {
		return cp
	}
	if len(fk.Columns) == 0 || len(fk.Columns) != len(fk.RefColumns) || strings.TrimSpace(fk.RefTable) == "" {
		cp.recordErr(ErrInvalidForeignKey)
		return cp
	}
	if !cp.hasPending || len(cp.stmt.joins) == 0 {
		cp.recordErr(ErrNilOperand)
		return cp
	}
	pending := cp.stmt.joins[len(cp.stmt.joins)-1]
	if isNilNode(pending.tbl) {
		cp.recordErr(ErrNilTable)
		return cp
	}
	prev := make([]node, 0, len(cp.stmt.joins))
	if !isNilNode(cp.stmt.from) {
		prev = append(prev, cp.stmt.from)
	}
	for i := 0; i < len(cp.stmt.joins)-1; i++ {
		if !isSemiAntiJoin(cp.stmt.joins[i]) && !isNilNode(cp.stmt.joins[i].tbl) {
			prev = append(prev, cp.stmt.joins[i].tbl)
		}
	}
	localInfo, refInfo, ok := resolveOnKeyParties(prev, pending.tbl, fk)
	if !ok {
		cp.recordErr(ErrInvalidForeignKey)
		return cp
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
