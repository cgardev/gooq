package gooq

import (
	"context"
	"database/sql"
)

// The SELECT step interfaces encode the legal clause order in the type system.
// Each method returns the interface describing the clauses that may legally
// follow, and optional clauses are skipped by embedding a later step interface.
// A caller therefore cannot, for example, place WHERE after GROUP BY, but may
// omit WHERE entirely.

// SelectFromStep is the state immediately after the projection is chosen.
// Distinct may be applied here, before the FROM clause, and returns the same
// step so the projection can still be followed by From. It embeds Subquery so a
// SELECT may be used as a sub-expression (EXISTS, IN, or scalar) at any point in
// its construction.
type SelectFromStep[R any] interface {
	SelectWhereStep[R]
	From(t Table) SelectJoinStep[R]
	// Distinct marks the query as SELECT DISTINCT. It is idempotent and may be
	// called before From.
	Distinct() SelectFromStep[R]
}

// SelectJoinStep allows joining further tables or, by embedding
// SelectWhereStep, skipping straight to WHERE and beyond.
type SelectJoinStep[R any] interface {
	SelectWhereStep[R]
	Join(t Table) SelectOnStep[R]
	InnerJoin(t Table) SelectOnStep[R]
	LeftJoin(t Table) SelectOnStep[R]
	RightJoin(t Table) SelectOnStep[R]
}

// SelectOnStep requires the join condition before any further clause.
type SelectOnStep[R any] interface {
	On(c Condition) SelectJoinStep[R]
}

// SelectWhereStep allows a WHERE clause or, by embedding SelectGroupByStep,
// skipping it.
type SelectWhereStep[R any] interface {
	SelectGroupByStep[R]
	Where(c Condition) SelectConditionStep[R]
}

// SelectConditionStep allows extending the WHERE predicate with AND/OR.
type SelectConditionStep[R any] interface {
	SelectGroupByStep[R]
	And(c Condition) SelectConditionStep[R]
	Or(c Condition) SelectConditionStep[R]
}

// SelectGroupByStep allows a GROUP BY clause or skipping to ORDER BY and limit.
type SelectGroupByStep[R any] interface {
	SelectOrderByStep[R]
	GroupBy(fields ...AnyField) SelectHavingStep[R]
}

// SelectHavingStep allows a HAVING clause after GROUP BY.
type SelectHavingStep[R any] interface {
	SelectOrderByStep[R]
	Having(c Condition) SelectOrderByStep[R]
}

// SelectOrderByStep allows an ORDER BY clause or skipping to limit.
type SelectOrderByStep[R any] interface {
	SelectLimitStep[R]
	OrderBy(orders ...OrderField) SelectLimitStep[R]
}

// SelectLimitStep allows a LIMIT and/or OFFSET clause, a row-locking clause, or
// terminal execution. Both Limit and Offset return SelectLimitStep so they may
// be chained in either order or used independently (a bare OFFSET is legal).
type SelectLimitStep[R any] interface {
	SelectLockStep[R]
	Limit(n int64) SelectLimitStep[R]
	Offset(n int64) SelectLimitStep[R]
}

// SelectLockStep allows a row-locking clause (FOR UPDATE / FOR SHARE, optionally
// SKIP LOCKED) after ORDER BY, LIMIT, and OFFSET, or terminal execution. The
// locking clause is rendered for PostgreSQL and silently omitted for SQLite,
// which has no such clause.
type SelectLockStep[R any] interface {
	SelectFinalStep[R]
	// ForUpdate adds a FOR UPDATE locking clause to the query.
	ForUpdate() SelectLockStep[R]
	// ForShare adds a FOR SHARE locking clause to the query.
	ForShare() SelectLockStep[R]
	// SkipLocked appends SKIP LOCKED to the locking clause, so locked rows are
	// skipped rather than waited on. It is meaningful only after ForUpdate or
	// ForShare.
	SkipLocked() SelectLockStep[R]
}

// SelectFinalStep is the terminal state: render the SQL or execute the query.
// It embeds Subquery so a fully built SELECT can also serve as a sub-expression.
type SelectFinalStep[R any] interface {
	Subquery
	// Fetch executes the query and returns every row mapped to R.
	Fetch(ctx context.Context, db Querier) ([]R, error)
	// FetchOne returns the single row, the zero value when no row matches, or
	// ErrTooManyRows when more than one row matches.
	FetchOne(ctx context.Context, db Querier) (R, error)
	// FetchSingle returns the single row, sql.ErrNoRows when none matches, or
	// ErrTooManyRows when more than one matches.
	FetchSingle(ctx context.Context, db Querier) (R, error)
	// FetchOptional returns the single row and true, the zero value and false
	// when no row matches, or ErrTooManyRows when more than one row matches.
	FetchOptional(ctx context.Context, db Querier) (R, bool, error)
	// SQL renders the query using the dialect bound to the query (PostgreSQL by
	// default, or whatever was selected via Using).
	SQL() (string, []any, error)
	// SQLFor renders the query using an explicit dialect.
	SQLFor(d Dialect) (string, []any, error)
	// Using selects the dialect used by SQL, Fetch, FetchOne, and FetchSingle.
	Using(d Dialect) SelectFinalStep[R]

	// Union combines this query with another over the same row type, removing
	// duplicate rows.
	Union(other SelectFinalStep[R]) SelectFinalStep[R]
	// UnionAll combines this query with another over the same row type, keeping
	// duplicate rows.
	UnionAll(other SelectFinalStep[R]) SelectFinalStep[R]
	// Intersect returns the rows common to this query and another over the same
	// row type.
	Intersect(other SelectFinalStep[R]) SelectFinalStep[R]
	// Except returns the rows of this query that do not appear in another over
	// the same row type.
	Except(other SelectFinalStep[R]) SelectFinalStep[R]
}

// selectStmt is the SELECT abstract syntax tree node.
type selectStmt struct {
	distinct   bool
	projection []node
	from       node
	joins      []*joinClause
	where      node
	groupBy    []node
	having     node
	orderBy    []node
	limit      *int64
	offset     *int64
	// lockMode holds the row-locking strength ("FOR UPDATE" or "FOR SHARE"), or
	// the empty string when no locking clause is requested. skipLocked appends
	// SKIP LOCKED. Both are rendered through the dialect, which omits them for
	// SQLite.
	lockMode   string
	skipLocked bool
	err        error
}

func (s *selectStmt) clone() *selectStmt {
	if s == nil {
		return nil
	}
	cp := *s
	cp.projection = append([]node(nil), s.projection...)
	cp.groupBy = append([]node(nil), s.groupBy...)
	cp.orderBy = append([]node(nil), s.orderBy...)
	if len(s.joins) > 0 {
		cp.joins = make([]*joinClause, len(s.joins))
		for i, j := range s.joins {
			jc := *j
			cp.joins[i] = &jc
		}
	}
	return &cp
}

func (s *selectStmt) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	b.writeString("SELECT ")
	if s.distinct {
		b.writeString("DISTINCT ")
	}
	b.declareAlias = true
	renderList(b, s.projection)
	b.declareAlias = false

	if s.from != nil {
		b.writeString(" FROM ")
		s.from.render(b)
	}
	for _, j := range s.joins {
		j.render(b)
	}
	if s.where != nil {
		b.writeString(" WHERE ")
		s.where.render(b)
	}
	if len(s.groupBy) > 0 {
		b.writeString(" GROUP BY ")
		renderList(b, s.groupBy)
	}
	if s.having != nil {
		b.writeString(" HAVING ")
		s.having.render(b)
	}
	if len(s.orderBy) > 0 {
		b.writeString(" ORDER BY ")
		renderList(b, s.orderBy)
	}
	b.dialect.renderLimit(b, s.limit, s.offset)
	b.dialect.renderLock(b, s.lockMode, s.skipLocked)
}

// joinClause is a single JOIN node.
type joinClause struct {
	kind string // "JOIN", "INNER JOIN", "LEFT JOIN", "RIGHT JOIN"
	tbl  node
	on   node
}

func (j *joinClause) render(b *builder) {
	if isNilNode(j.tbl) {
		b.setError(ErrNilTable)
		return
	}
	if isNilNode(j.on) {
		b.setError(ErrNilOperand)
		return
	}
	b.writeString(" ")
	b.writeString(j.kind)
	b.writeString(" ")
	j.tbl.render(b)
	b.writeString(" ON ")
	j.on.render(b)
}

// selectBuilder implements the SELECT step chain using copy-on-write cloning so
// branching a partially built query never mutates earlier variants.
type selectBuilder[R any] struct {
	stmt       *selectStmt
	setOp      *setOpStmt
	scan       func(*sql.Rows) (R, error)
	dialect    Dialect
	hasPending bool
}

func newSelect[R any](projection []node, scan func(*sql.Rows) (R, error)) *selectBuilder[R] {
	stmt := &selectStmt{projection: append([]node(nil), projection...)}
	return &selectBuilder[R]{
		stmt:    stmt,
		scan:    scan,
		dialect: Postgres(),
	}
}

func (s *selectBuilder[R]) clone() *selectBuilder[R] {
	return &selectBuilder[R]{
		stmt:       s.stmt.clone(),
		setOp:      s.setOp.clone(),
		scan:       s.scan,
		dialect:    s.dialect,
		hasPending: s.hasPending,
	}
}

// queryNode returns the node this builder renders: the set-operation node when
// present, otherwise the plain SELECT statement.
func (s *selectBuilder[R]) queryNode() node {
	if s.setOp != nil {
		return s.setOp
	}
	return s.stmt
}

func (s *selectBuilder[R]) render(b *builder) { s.queryNode().render(b) }

func (s *selectBuilder[R]) Distinct() SelectFromStep[R] {
	cp := s.clone()
	cp.stmt.distinct = true
	return cp
}

func (s *selectBuilder[R]) From(t Table) SelectJoinStep[R] {
	cp := s.clone()
	if isNilTable(t) {
		cp.stmt.err = ErrNilTable
		return cp
	}
	cp.stmt.from = t
	return cp
}

func (s *selectBuilder[R]) addJoin(kind string, t Table) SelectOnStep[R] {
	cp := s.clone()
	if isNilTable(t) {
		cp.stmt.err = ErrNilTable
	}
	j := &joinClause{kind: kind, tbl: t}
	cp.stmt.joins = append(cp.stmt.joins, j)
	cp.hasPending = true
	return cp
}

func (s *selectBuilder[R]) Join(t Table) SelectOnStep[R]      { return s.addJoin("JOIN", t) }
func (s *selectBuilder[R]) InnerJoin(t Table) SelectOnStep[R] { return s.addJoin("INNER JOIN", t) }
func (s *selectBuilder[R]) LeftJoin(t Table) SelectOnStep[R]  { return s.addJoin("LEFT JOIN", t) }
func (s *selectBuilder[R]) RightJoin(t Table) SelectOnStep[R] { return s.addJoin("RIGHT JOIN", t) }

func (s *selectBuilder[R]) On(c Condition) SelectJoinStep[R] {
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

func (s *selectBuilder[R]) Where(c Condition) SelectConditionStep[R] {
	cp := s.clone()
	if isNilNode(c) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	cp.stmt.where = c
	return cp
}

func (s *selectBuilder[R]) whereBool(op string, c Condition) SelectConditionStep[R] {
	cp := s.clone()
	cp.stmt.where = combineBool(cp.stmt.where, op, c)
	return cp
}

func (s *selectBuilder[R]) And(c Condition) SelectConditionStep[R] { return s.whereBool("AND", c) }
func (s *selectBuilder[R]) Or(c Condition) SelectConditionStep[R]  { return s.whereBool("OR", c) }

func (s *selectBuilder[R]) GroupBy(fields ...AnyField) SelectHavingStep[R] {
	cp := s.clone()
	for _, f := range fields {
		cp.stmt.groupBy = append(cp.stmt.groupBy, f)
	}
	return cp
}

func (s *selectBuilder[R]) Having(c Condition) SelectOrderByStep[R] {
	cp := s.clone()
	if isNilNode(c) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	cp.stmt.having = c
	return cp
}

func (s *selectBuilder[R]) OrderBy(orders ...OrderField) SelectLimitStep[R] {
	cp := s.clone()
	for _, o := range orders {
		cp.stmt.orderBy = append(cp.stmt.orderBy, o)
	}
	return cp
}

func (s *selectBuilder[R]) Limit(n int64) SelectLimitStep[R] {
	cp := s.clone()
	v := n
	cp.stmt.limit = &v
	return cp
}

func (s *selectBuilder[R]) Offset(n int64) SelectLimitStep[R] {
	cp := s.clone()
	v := n
	cp.stmt.offset = &v
	return cp
}

func (s *selectBuilder[R]) Using(d Dialect) SelectFinalStep[R] {
	cp := s.clone()
	cp.dialect = d
	return cp
}

func (s *selectBuilder[R]) SQL() (string, []any, error) {
	return s.SQLFor(s.dialect)
}

func (s *selectBuilder[R]) SQLFor(d Dialect) (string, []any, error) {
	b := newBuilder(d)
	s.queryNode().render(b)
	return b.result()
}

func (s *selectBuilder[R]) Fetch(ctx context.Context, db Querier) ([]R, error) {
	query, args, err := s.SQL()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []R
	for rows.Next() {
		r, err := s.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// fetchAtMostOne executes the query and stops after the second row so
// single-row fetches fail fast with ErrTooManyRows without buffering the entire
// result set.
func (s *selectBuilder[R]) fetchAtMostOne(ctx context.Context, db Querier) (R, bool, error) {
	var zero R
	query, args, err := s.SQL()
	if err != nil {
		return zero, false, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return zero, false, err
	}
	defer rows.Close()

	if !rows.Next() {
		return zero, false, rows.Err()
	}
	first, err := s.scan(rows)
	if err != nil {
		return zero, false, err
	}
	if rows.Next() {
		return zero, false, ErrTooManyRows
	}
	if err := rows.Err(); err != nil {
		return zero, false, err
	}
	return first, true, nil
}

func (s *selectBuilder[R]) FetchOne(ctx context.Context, db Querier) (R, error) {
	row, _, err := s.fetchAtMostOne(ctx, db)
	return row, err
}

func (s *selectBuilder[R]) FetchSingle(ctx context.Context, db Querier) (R, error) {
	row, ok, err := s.fetchAtMostOne(ctx, db)
	if err != nil {
		return row, err
	}
	if !ok {
		return row, sql.ErrNoRows
	}
	return row, nil
}

// FetchOptional returns the single row and true, the zero value and false when
// the query matches no row, or ErrTooManyRows when it matches more than one.
func (s *selectBuilder[R]) FetchOptional(ctx context.Context, db Querier) (R, bool, error) {
	return s.fetchAtMostOne(ctx, db)
}
