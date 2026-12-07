package gooq

import (
	"context"
	"database/sql"
	"iter"
	"strings"
)

// Statement is any SQL statement that renders SQL and bind arguments. Every
// SELECT, INSERT, UPDATE, and DELETE step satisfies Statement.
type Statement interface {
	node
	SQL() (string, []any, error)
	SQLFor(d Dialect) (string, []any, error)
}

// SelectQuery is any SELECT step producing rows of type R. Every Select*Step[R]
// satisfies SelectQuery[R], so set operations and helpers accept queries at any
// stage of construction.
type SelectQuery[R any] interface {
	Statement
	Subquery
	Fetch(ctx context.Context, db Querier) ([]R, error)
	FetchOne(ctx context.Context, db Querier) (R, error)
	FetchSingle(ctx context.Context, db Querier) (R, error)
	FetchOptional(ctx context.Context, db Querier) (R, bool, error)
	FetchAny(ctx context.Context, db Querier) (R, bool, error)
	FetchSeq(ctx context.Context, db Querier) iter.Seq2[R, error]
	FetchExists(ctx context.Context, db Querier) (bool, error)
	FetchCount(ctx context.Context, db Querier) (int64, error)
	selectCore() *selectBuilder[R]
}

// The SELECT step structs encode legal SQL clause ordering in the type system
// while remaining concrete types so Go 1.27 generic methods on SelectFinalStep
// promote cleanly across every step in the chain.

// SelectFinalStep is the terminal state: render the SQL, combine with a set
// operation, or execute the query.
type SelectFinalStep[R any] struct {
	b *selectBuilder[R]
}

// SelectLockStep allows a row-locking clause (FOR UPDATE / FOR SHARE,
// optionally SKIP LOCKED) after ORDER BY, LIMIT, and OFFSET, or terminal
// execution.
type SelectLockStep[R any] struct {
	SelectFinalStep[R]
}

// SelectSetOpLimitStep allows LIMIT and OFFSET on a compound set operation
// without exposing row locking, which PostgreSQL forbids on UNION/INTERSECT/EXCEPT.
type SelectSetOpLimitStep[R any] struct {
	SelectFinalStep[R]
}

// SelectSetOpOrderByStep allows ORDER BY, LIMIT, and OFFSET on a compound set
// operation.
type SelectSetOpOrderByStep[R any] struct {
	SelectSetOpLimitStep[R]
}

// SelectLimitStep allows a LIMIT and/or OFFSET clause, a row-locking clause, or
// terminal execution.
type SelectLimitStep[R any] struct {
	SelectLockStep[R]
}

// SelectOrderByStep allows an ORDER BY clause or skipping to limit.
type SelectOrderByStep[R any] struct {
	SelectLimitStep[R]
}

// SelectWindowStep allows named WINDOW clauses after HAVING (or GROUP BY /
// WHERE / FROM) and before ORDER BY.
type SelectWindowStep[R any] struct {
	SelectOrderByStep[R]
}

// SelectHavingStep allows a HAVING clause after GROUP BY.
type SelectHavingStep[R any] struct {
	SelectWindowStep[R]
}

// SelectGroupByStep allows a GROUP BY clause or skipping to WINDOW, ORDER BY,
// and limit.
type SelectGroupByStep[R any] struct {
	SelectWindowStep[R]
}

// SelectConditionStep allows extending the WHERE predicate with AND/OR.
type SelectConditionStep[R any] struct {
	SelectGroupByStep[R]
}

// SelectWhereStep allows a WHERE clause or skipping straight to GROUP BY and
// beyond.
type SelectWhereStep[R any] struct {
	SelectGroupByStep[R]
}

// SelectJoinStep allows joining further tables or skipping straight to WHERE.
type SelectJoinStep[R any] struct {
	SelectWhereStep[R]
}

// SelectOnStep requires a join condition before any further clause.
type SelectOnStep[R any] struct {
	b *selectBuilder[R]
}

// SelectFromStep is the state immediately after the projection is chosen.
type SelectFromStep[R any] struct {
	SelectWhereStep[R]
}

func wrapFinal[R any](b *selectBuilder[R]) SelectFinalStep[R] { return SelectFinalStep[R]{b: b} }
func wrapSetOpLimit[R any](b *selectBuilder[R]) SelectSetOpLimitStep[R] {
	return SelectSetOpLimitStep[R]{SelectFinalStep: wrapFinal(b)}
}
func wrapSetOpOrderBy[R any](b *selectBuilder[R]) SelectSetOpOrderByStep[R] {
	return SelectSetOpOrderByStep[R]{SelectSetOpLimitStep: wrapSetOpLimit(b)}
}
func wrapLock[R any](b *selectBuilder[R]) SelectLockStep[R] {
	return SelectLockStep[R]{SelectFinalStep: wrapFinal(b)}
}
func wrapLimit[R any](b *selectBuilder[R]) SelectLimitStep[R] {
	return SelectLimitStep[R]{SelectLockStep: wrapLock(b)}
}
func wrapOrderBy[R any](b *selectBuilder[R]) SelectOrderByStep[R] {
	return SelectOrderByStep[R]{SelectLimitStep: wrapLimit(b)}
}
func wrapWindow[R any](b *selectBuilder[R]) SelectWindowStep[R] {
	return SelectWindowStep[R]{SelectOrderByStep: wrapOrderBy(b)}
}
func wrapHaving[R any](b *selectBuilder[R]) SelectHavingStep[R] {
	return SelectHavingStep[R]{SelectWindowStep: wrapWindow(b)}
}
func wrapGroupBy[R any](b *selectBuilder[R]) SelectGroupByStep[R] {
	return SelectGroupByStep[R]{SelectWindowStep: wrapWindow(b)}
}
func wrapCondition[R any](b *selectBuilder[R]) SelectConditionStep[R] {
	return SelectConditionStep[R]{SelectGroupByStep: wrapGroupBy(b)}
}
func wrapWhere[R any](b *selectBuilder[R]) SelectWhereStep[R] {
	return SelectWhereStep[R]{SelectGroupByStep: wrapGroupBy(b)}
}
func wrapJoin[R any](b *selectBuilder[R]) SelectJoinStep[R] {
	return SelectJoinStep[R]{SelectWhereStep: wrapWhere(b)}
}
func wrapOn[R any](b *selectBuilder[R]) SelectOnStep[R] { return SelectOnStep[R]{b: b} }
func wrapFrom[R any](b *selectBuilder[R]) SelectFromStep[R] {
	return SelectFromStep[R]{SelectWhereStep: wrapWhere(b)}
}

func nilSelectBuilder[R any]() *selectBuilder[R] {
	return &selectBuilder[R]{
		stmt:    &selectStmt{err: ErrNilOperand},
		dialect: Postgres(),
	}
}

func (s SelectFinalStep[R]) builder() *selectBuilder[R] {
	if s.b == nil {
		return nilSelectBuilder[R]()
	}
	return s.b
}

func (s SelectFinalStep[R]) selectCore() *selectBuilder[R] { return s.b }

func (s SelectFinalStep[R]) boundDialect() Dialect   { return s.builder().dialect }
func (s SelectFinalStep[R]) isDialectExplicit() bool { return s.builder().dialectExplicit }

func (s SelectFinalStep[R]) projectionFields() []node    { return s.builder().projectionFields() }
func (s SelectFinalStep[R]) render(b *builder)           { s.builder().render(b) }
func (s SelectFinalStep[R]) renderSubquery(b *builder)   { s.builder().renderSubquery(b) }
func (s SelectFinalStep[R]) SQL() (string, []any, error) { return s.builder().SQL() }
func (s SelectFinalStep[R]) SQLFor(d Dialect) (string, []any, error) {
	return s.builder().SQLFor(d)
}
func (s SelectFinalStep[R]) sqlForQuerier(q Querier) (string, []any, error) {
	return s.builder().sqlForQuerier(q)
}

// Using selects the dialect used by SQL and fetch methods.
func (s SelectFinalStep[R]) Using(d Dialect) SelectFinalStep[R] {
	return wrapFinal(s.builder().using(d))
}

// Fetch executes the query and returns every row mapped to R.
func (s SelectFinalStep[R]) Fetch(ctx context.Context, db Querier) ([]R, error) {
	return s.builder().fetch(ctx, db)
}

// FetchOne returns the single row, the zero value when no row matches, or
// ErrTooManyRows when more than one row matches.
func (s SelectFinalStep[R]) FetchOne(ctx context.Context, db Querier) (R, error) {
	return s.builder().fetchOne(ctx, db)
}

// FetchSingle returns the single row, sql.ErrNoRows when none matches, or
// ErrTooManyRows when more than one row matches.
func (s SelectFinalStep[R]) FetchSingle(ctx context.Context, db Querier) (R, error) {
	return s.builder().fetchSingle(ctx, db)
}

// FetchOptional returns the single row and true, the zero value and false when
// no row matches, or ErrTooManyRows when more than one row matches.
func (s SelectFinalStep[R]) FetchOptional(ctx context.Context, db Querier) (R, bool, error) {
	return s.builder().fetchOptional(ctx, db)
}

// Union combines this query with another over the same row type, removing
// duplicate rows.
func (s SelectFinalStep[R]) Union(other SelectQuery[R]) SelectSetOpOrderByStep[R] {
	return wrapSetOpOrderBy(s.builder().combineSetOp("UNION", other))
}

// UnionAll combines this query with another over the same row type, keeping
// duplicate rows.
func (s SelectFinalStep[R]) UnionAll(other SelectQuery[R]) SelectSetOpOrderByStep[R] {
	return wrapSetOpOrderBy(s.builder().combineSetOp("UNION ALL", other))
}

// Intersect returns the distinct rows common to this query and another.
func (s SelectFinalStep[R]) Intersect(other SelectQuery[R]) SelectSetOpOrderByStep[R] {
	return wrapSetOpOrderBy(s.builder().combineSetOp("INTERSECT", other))
}

// IntersectAll returns the rows common to this query and another, preserving
// duplicate multiplicity. Supported on PostgreSQL; SQLite records
// ErrSetOpUnsupported.
func (s SelectFinalStep[R]) IntersectAll(other SelectQuery[R]) SelectSetOpOrderByStep[R] {
	return wrapSetOpOrderBy(s.builder().combineSetOp("INTERSECT ALL", other))
}

// Except returns the distinct rows of this query not present in another.
func (s SelectFinalStep[R]) Except(other SelectQuery[R]) SelectSetOpOrderByStep[R] {
	return wrapSetOpOrderBy(s.builder().combineSetOp("EXCEPT", other))
}

// ExceptAll returns the rows of this query not present in another, preserving
// duplicate multiplicity. Supported on PostgreSQL; SQLite records
// ErrSetOpUnsupported.
func (s SelectFinalStep[R]) ExceptAll(other SelectQuery[R]) SelectSetOpOrderByStep[R] {
	return wrapSetOpOrderBy(s.builder().combineSetOp("EXCEPT ALL", other))
}

// OrderBy adds one or more ORDER BY terms to a compound set operation.
func (s SelectSetOpOrderByStep[R]) OrderBy(orders ...OrderField) SelectSetOpLimitStep[R] {
	return wrapSetOpLimit(s.builder().orderBy(orders))
}

// Limit sets the LIMIT clause on a compound set operation.
func (s SelectSetOpLimitStep[R]) Limit(n int64) SelectSetOpLimitStep[R] {
	return wrapSetOpLimit(s.builder().limit(n))
}

// Offset sets the OFFSET clause on a compound set operation.
func (s SelectSetOpLimitStep[R]) Offset(n int64) SelectSetOpLimitStep[R] {
	return wrapSetOpLimit(s.builder().offset(n))
}

// Distinct marks the query as SELECT DISTINCT.
func (s SelectFromStep[R]) Distinct() SelectFromStep[R] {
	return wrapFrom(s.builder().distinct())
}

// From sets the primary table of the SELECT query.
func (s SelectFromStep[R]) From(t Table) SelectJoinStep[R] {
	return wrapJoin(s.builder().from(t))
}

// Join adds an unqualified JOIN clause.
func (s SelectJoinStep[R]) Join(t Table) SelectOnStep[R] {
	return wrapOn(s.builder().addJoin("JOIN", t))
}

// InnerJoin adds an INNER JOIN clause.
func (s SelectJoinStep[R]) InnerJoin(t Table) SelectOnStep[R] {
	return wrapOn(s.builder().addJoin("INNER JOIN", t))
}

// LeftJoin adds a LEFT JOIN clause.
func (s SelectJoinStep[R]) LeftJoin(t Table) SelectOnStep[R] {
	return wrapOn(s.builder().addJoin("LEFT JOIN", t))
}

// RightJoin adds a RIGHT JOIN clause.
func (s SelectJoinStep[R]) RightJoin(t Table) SelectOnStep[R] {
	return wrapOn(s.builder().addJoin("RIGHT JOIN", t))
}

// On supplies the join condition for the pending JOIN.
func (s SelectOnStep[R]) On(c Condition) SelectJoinStep[R] {
	if s.b == nil {
		return wrapJoin(nilSelectBuilder[R]())
	}
	return wrapJoin(s.b.on(c))
}

// Where sets the WHERE predicate of the SELECT query.
func (s SelectWhereStep[R]) Where(c Condition) SelectConditionStep[R] {
	return wrapCondition(s.builder().where(c))
}

// And extends the WHERE predicate with a logical AND.
func (s SelectConditionStep[R]) And(c Condition) SelectConditionStep[R] {
	return wrapCondition(s.builder().whereBool("AND", c))
}

// Or extends the WHERE predicate with a logical OR.
func (s SelectConditionStep[R]) Or(c Condition) SelectConditionStep[R] {
	return wrapCondition(s.builder().whereBool("OR", c))
}

// GroupBy adds one or more GROUP BY expressions.
func (s SelectGroupByStep[R]) GroupBy(fields ...AnyField) SelectHavingStep[R] {
	return wrapHaving(s.builder().groupBy(fields))
}

// Having sets the HAVING predicate after GROUP BY.
func (s SelectHavingStep[R]) Having(c Condition) SelectWindowStep[R] {
	return wrapWindow(s.builder().having(c))
}

// Window declares a named window specification ("WINDOW name AS (...)")
// referenceable via OverName(name) in the projection or ORDER BY.
func (s SelectWindowStep[R]) Window(name string, spec WindowSpec) SelectWindowStep[R] {
	return wrapWindow(s.builder().window(name, spec))
}

// OrderBy adds one or more ORDER BY terms.
func (s SelectOrderByStep[R]) OrderBy(orders ...OrderField) SelectLimitStep[R] {
	return wrapLimit(s.builder().orderBy(orders))
}

// Limit sets the LIMIT clause.
func (s SelectLimitStep[R]) Limit(n int64) SelectLimitStep[R] {
	return wrapLimit(s.builder().limit(n))
}

// Offset sets the OFFSET clause.
func (s SelectLimitStep[R]) Offset(n int64) SelectLimitStep[R] {
	return wrapLimit(s.builder().offset(n))
}

// selectStmt is the SELECT abstract syntax tree node.
type selectStmt struct {
	with       *withClause
	distinct   bool
	distinctOn []node
	projection []node
	from       node
	joins      []*joinClause
	where      node
	seeks      []seekClause
	groupBy    []node
	having     node
	windows    []windowDef
	orderBy    []node
	limit      *int64
	limitNode  node
	offset     *int64
	offsetNode node
	withTies   bool
	lockMode   string
	skipLocked bool
	err        error
}

func (s *selectStmt) clone() *selectStmt {
	if s == nil {
		return nil
	}
	cp := *s
	cp.with = s.with.clone()
	cp.distinctOn = append([]node(nil), s.distinctOn...)
	cp.projection = append([]node(nil), s.projection...)
	if len(s.seeks) > 0 {
		cp.seeks = make([]seekClause, len(s.seeks))
		for i, sc := range s.seeks {
			cp.seeks[i] = seekClause{
				specs:    append([]seekSpec(nil), sc.specs...),
				backward: sc.backward,
			}
		}
	}
	cp.groupBy = append([]node(nil), s.groupBy...)
	if len(s.windows) > 0 {
		cp.windows = make([]windowDef, len(s.windows))
		for i, w := range s.windows {
			cp.windows[i] = windowDef{name: w.name, spec: w.spec.clone()}
		}
	}
	cp.orderBy = append([]node(nil), s.orderBy...)
	if len(s.joins) > 0 {
		cp.joins = make([]*joinClause, len(s.joins))
		for i, j := range s.joins {
			jc := *j
			jc.usingCols = append([]string(nil), j.usingCols...)
			cp.joins[i] = &jc
		}
	}
	return &cp
}

func renderQueryTail(b *builder, orderBy []node, limit *int64, limitNode node, offset *int64, offsetNode node, withTies bool, lockMode string, skipLocked bool) {
	if len(orderBy) > 0 {
		b.writeString(" ORDER BY ")
		renderList(b, orderBy)
	}
	renderPagination(b, limit, limitNode, offset, offsetNode, withTies, len(orderBy) > 0)
	b.dialect.renderLock(b, lockMode, skipLocked)
}

func (s *selectStmt) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	if len(s.distinctOn) > 0 && len(s.seeks) > 0 {
		s.renderDistinctOnSeek(b)
		return
	}
	if s.with != nil {
		s.with.render(b)
	}
	b.writeString("SELECT ")
	if len(s.distinctOn) > 0 {
		if b.dialect.Name() == "sqlite" {
			b.setError(ErrDistinctOnUnsupported)
			return
		}
		b.writeString("DISTINCT ON (")
		renderList(b, s.distinctOn)
		b.writeString(") ")
	} else if s.distinct {
		b.writeString("DISTINCT ")
	}
	renderProjectionList(b, s.projection)

	whereSemi := renderFromAndJoins(b, s.from, s.joins)

	seekInHaving := s.seekBelongsInHaving()
	var effWhere node
	for _, sa := range whereSemi {
		effWhere = combineBool(effWhere, "AND", newCondition(sa))
	}
	if s.where != nil {
		effWhere = combineBool(effWhere, "AND", newCondition(s.where))
	}
	if !seekInHaving {
		effWhere = combineSeekClauses(effWhere, s.seeks)
	}
	if effWhere != nil {
		b.writeString(" WHERE ")
		effWhere.render(b)
	}
	if len(s.groupBy) > 0 {
		b.writeString(" GROUP BY ")
		renderList(b, s.groupBy)
	}
	effHaving := s.having
	if seekInHaving {
		effHaving = combineSeekClauses(effHaving, s.seeks)
	}
	if effHaving != nil {
		b.writeString(" HAVING ")
		effHaving.render(b)
	}
	if len(s.windows) > 0 {
		b.writeString(" WINDOW ")
		for i, w := range s.windows {
			if i > 0 {
				b.writeString(", ")
			}
			b.writeIdentifier(w.name)
			b.writeString(" AS (")
			w.spec.renderBody(b)
			b.writeString(")")
		}
	}
	renderQueryTail(b, s.orderBy, s.limit, s.limitNode, s.offset, s.offsetNode, s.withTies, s.lockMode, s.skipLocked)
}

// joinClause is a single JOIN node.
type joinClause struct {
	kind      string
	tbl       node
	on        node
	usingCols []string
	noCond    bool
	lateral   bool
}

func (j *joinClause) render(b *builder) {
	if j.lateral && b.dialect.Name() == "sqlite" {
		b.setError(ErrLateralUnsupported)
		return
	}
	if isNilNode(j.tbl) {
		b.setError(ErrNilTable)
		return
	}
	b.writeString(" ")
	b.writeString(j.kind)
	b.writeString(" ")
	if j.lateral {
		b.writeString("LATERAL ")
	}
	j.tbl.render(b)
	if j.noCond {
		return
	}
	if len(j.usingCols) > 0 {
		b.writeString(" USING (")
		for i, col := range j.usingCols {
			if i > 0 {
				b.writeString(", ")
			}
			b.writeIdentifier(col)
		}
		b.writeString(")")
		return
	}
	if isNilNode(j.on) {
		b.setError(ErrNilOperand)
		return
	}
	b.writeString(" ON ")
	j.on.render(b)
}

// selectBuilder implements the SELECT step chain using copy-on-write cloning so
// branching a partially built query never mutates earlier variants.
type selectBuilder[R any] struct {
	stmt            *selectStmt
	setOp           *setOpStmt
	scan            func(*sql.Rows) (R, error)
	dialect         Dialect
	dialectExplicit bool
	hasPending      bool
}

func newSelect[R any](projection []node, scan func(*sql.Rows) (R, error)) SelectFromStep[R] {
	stmt := &selectStmt{projection: append([]node(nil), projection...)}
	return wrapFrom(&selectBuilder[R]{
		stmt:    stmt,
		scan:    scan,
		dialect: Postgres(),
	})
}

func (s *selectBuilder[R]) clone() *selectBuilder[R] {
	return &selectBuilder[R]{
		stmt:            s.stmt.clone(),
		setOp:           s.setOp.clone(),
		scan:            s.scan,
		dialect:         s.dialect,
		dialectExplicit: s.dialectExplicit,
		hasPending:      s.hasPending,
	}
}

func (s *selectBuilder[R]) queryNode() node {
	if s.setOp != nil {
		return s.setOp
	}
	return s.stmt
}

func (s *selectBuilder[R]) render(b *builder) { s.queryNode().render(b) }

func (s *selectBuilder[R]) distinct() *selectBuilder[R] {
	cp := s.clone()
	cp.stmt.distinct = true
	return cp
}

func (s *selectBuilder[R]) from(t Table) *selectBuilder[R] {
	cp := s.clone()
	if isNilTable(t) {
		cp.stmt.err = ErrNilTable
		return cp
	}
	cp.stmt.from = t
	return cp
}

func (s *selectBuilder[R]) addJoin(kind string, t Table) *selectBuilder[R] {
	cp := s.clone()
	if isNilTable(t) {
		cp.stmt.err = ErrNilTable
	}
	j := &joinClause{kind: kind, tbl: t}
	cp.stmt.joins = append(cp.stmt.joins, j)
	cp.hasPending = true
	return cp
}

func (s *selectBuilder[R]) on(c Condition) *selectBuilder[R] {
	cp := s.clone()
	if isNilNode(c) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	if cp.hasPending && len(cp.stmt.joins) > 0 {
		cp.stmt.joins[len(cp.stmt.joins)-1].on = c
		cp.hasPending = false
	}
	return cp
}

func (s *selectBuilder[R]) where(c Condition) *selectBuilder[R] {
	cp := s.clone()
	if isNilNode(c) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	cp.stmt.where = c
	return cp
}

func (s *selectBuilder[R]) whereBool(op string, c Condition) *selectBuilder[R] {
	cp := s.clone()
	cp.stmt.where = combineBool(cp.stmt.where, op, c)
	return cp
}

func (s *selectBuilder[R]) groupBy(fields []AnyField) *selectBuilder[R] {
	cp := s.clone()
	for _, f := range fields {
		if isNilNode(f) {
			cp.stmt.err = ErrNilOperand
			return cp
		}
		cp.stmt.groupBy = append(cp.stmt.groupBy, f)
	}
	return cp
}

func (s *selectBuilder[R]) having(c Condition) *selectBuilder[R] {
	cp := s.clone()
	if isNilNode(c) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	cp.stmt.having = c
	return cp
}

func (s *selectBuilder[R]) window(name string, spec WindowSpec) *selectBuilder[R] {
	cp := s.clone()
	if strings.TrimSpace(name) == "" {
		cp.recordErr(ErrInvalidWindowName)
		return cp
	}
	cp.stmt.windows = append(cp.stmt.windows, windowDef{name: name, spec: spec.spec.clone()})
	return cp
}

func (s *selectBuilder[R]) orderBy(orders []OrderField) *selectBuilder[R] {
	cp := s.clone()
	nodes := make([]node, 0, len(orders))
	for _, o := range orders {
		if isNilNode(o) {
			cp.recordErr(ErrNilOperand)
			return cp
		}
		nodes = append(nodes, o)
	}
	if cp.setOp != nil {
		cp.setOp.orderBy = append(cp.setOp.orderBy, nodes...)
		return cp
	}
	cp.stmt.orderBy = append(cp.stmt.orderBy, nodes...)
	return cp
}

func (s *selectBuilder[R]) limit(n int64) *selectBuilder[R] {
	cp := s.clone()
	v := n
	if cp.setOp != nil {
		cp.setOp.limit = &v
		cp.setOp.limitNode = nil
		return cp
	}
	cp.stmt.limit = &v
	cp.stmt.limitNode = nil
	return cp
}

func (s *selectBuilder[R]) offset(n int64) *selectBuilder[R] {
	cp := s.clone()
	v := n
	if cp.setOp != nil {
		cp.setOp.offset = &v
		cp.setOp.offsetNode = nil
		return cp
	}
	cp.stmt.offset = &v
	cp.stmt.offsetNode = nil
	return cp
}

func (s *selectBuilder[R]) recordErr(err error) {
	if s.setOp != nil {
		if s.setOp.err == nil {
			s.setOp.err = err
		}
		return
	}
	if s.stmt.err == nil {
		s.stmt.err = err
	}
}

func (s *selectBuilder[R]) using(d Dialect) *selectBuilder[R] {
	cp := s.clone()
	cp.dialect = d
	cp.dialectExplicit = d != nil
	return cp
}

func (s *selectBuilder[R]) SQL() (string, []any, error) {
	return s.SQLFor(s.dialect)
}

func (s *selectBuilder[R]) boundDialect() Dialect { return s.dialect }

func (s *selectBuilder[R]) projectionFields() []node {
	if s.setOp != nil {
		if p, ok := s.setOp.left.(projectionFieldsProvider); ok {
			return p.projectionFields()
		}
		return nil
	}
	if s.stmt != nil {
		return s.stmt.projection
	}
	return nil
}

func (s *selectBuilder[R]) SQLFor(d Dialect) (string, []any, error) {
	b := newBuilder(d)
	s.queryNode().render(b)
	return b.result()
}

func (s *selectBuilder[R]) sqlForQuerier(q Querier) (string, []any, error) {
	d, m := resolveDialectAndMapping(q, s.dialect, s.dialectExplicit)
	b := newBuilderWithMapping(d, m)
	s.queryNode().render(b)
	return b.result()
}

func (s *selectBuilder[R]) fetch(ctx context.Context, db Querier) ([]R, error) {
	return fetchRows(ctx, db, s, s.scan)
}

func (s *selectBuilder[R]) fetchAtMostOne(ctx context.Context, db Querier) (R, bool, error) {
	return fetchAtMostOneRows(ctx, db, s, s.scan)
}

func (s *selectBuilder[R]) fetchOne(ctx context.Context, db Querier) (R, error) {
	row, _, err := s.fetchAtMostOne(ctx, db)
	return row, err
}

func (s *selectBuilder[R]) fetchSingle(ctx context.Context, db Querier) (R, error) {
	row, ok, err := s.fetchAtMostOne(ctx, db)
	if err != nil {
		return row, err
	}
	if !ok {
		return row, sql.ErrNoRows
	}
	return row, nil
}

func (s *selectBuilder[R]) fetchOptional(ctx context.Context, db Querier) (R, bool, error) {
	return s.fetchAtMostOne(ctx, db)
}
