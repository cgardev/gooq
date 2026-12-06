package gooq

import (
	"context"
	"database/sql"
)

// upsertClause is the conflict-resolution tail of an INSERT statement. Its
// rendering is delegated to the active dialect, which emits the PostgreSQL and
// SQLite ON CONFLICT ... DO ... form.
type upsertClause struct {
	conflictCols []string
	doNothing    bool
	assignments  []Assignment
}

func (u *upsertClause) clone() *upsertClause {
	if u == nil {
		return nil
	}
	cp := *u
	cp.conflictCols = append([]string(nil), u.conflictCols...)
	cp.assignments = append([]Assignment(nil), u.assignments...)
	return &cp
}

// returningClause renders a RETURNING projection, or records an error when the
// dialect does not support it. Columns are emitted unqualified, which is the
// conventional and portable form. An empty column list renders RETURNING *.
type returningClause struct {
	cols []string
	err  error
}

func (r *returningClause) clone() *returningClause {
	if r == nil {
		return nil
	}
	return &returningClause{
		cols: append([]string(nil), r.cols...),
		err:  r.err,
	}
}

func (r *returningClause) render(b *builder) {
	if r.err != nil {
		b.setError(r.err)
		return
	}
	if !b.dialect.supportsReturning() {
		b.setError(ErrReturningUnsupported)
		return
	}
	b.writeString(" RETURNING ")
	if len(r.cols) == 0 {
		b.writeString("*")
		return
	}
	for i, c := range r.cols {
		if i > 0 {
			b.writeString(", ")
		}
		b.writeIdentifier(c)
	}
}

// newReturning builds a returning clause from a column list.
func newReturning(cols []AnyField) *returningClause {
	rc := &returningClause{}
	for _, c := range cols {
		if isNilNode(c) {
			rc.err = ErrNilOperand
			return rc
		}
		rc.cols = append(rc.cols, c.Name())
	}
	return rc
}

// rowNode is an immutable persistent linked-list node of INSERT value rows so
// copy-on-write branching stays O(1) per Values call.
type rowNode struct {
	prev *rowNode
	row  []node
	len  int
}

func (r *rowNode) toSlice() [][]node {
	if r == nil {
		return nil
	}
	out := make([][]node, r.len)
	for cur, i := r, r.len-1; cur != nil; cur, i = cur.prev, i-1 {
		out[i] = cur.row
	}
	return out
}

// insertStmt is the INSERT abstract syntax tree node.
type insertStmt struct {
	tableName     string
	columns       []string
	rows          *rowNode
	defaultValues bool
	// source, when set, supplies the inserted rows from a SELECT statement
	// ("INSERT INTO t (cols) SELECT ..."), rendered into the same builder as the
	// outer statement so placeholder numbering stays correct.
	source    Subquery
	upsert    *upsertClause
	returning *returningClause
	err       error
}

func (s *insertStmt) clone() *insertStmt {
	if s == nil {
		return nil
	}
	cp := *s
	cp.columns = append([]string(nil), s.columns...)
	cp.upsert = s.upsert.clone()
	cp.returning = s.returning.clone()
	return &cp
}

func (s *insertStmt) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	b.writeString("INSERT INTO ")
	b.writeIdentifier(s.tableName)

	if s.defaultValues {
		b.writeString(" DEFAULT VALUES")
		s.renderTail(b)
		return
	}

	if s.source != nil {
		if len(s.columns) == 0 {
			b.setError(ErrEmptyInsert)
			return
		}
		s.renderColumns(b)
		b.writeString(" ")
		s.source.(node).render(b)
		s.renderTail(b)
		return
	}

	rows := s.rows.toSlice()
	if len(s.columns) == 0 || len(rows) == 0 {
		b.setError(ErrEmptyInsert)
		return
	}

	s.renderColumns(b)
	b.writeString(" VALUES ")

	for ri, row := range rows {
		if len(row) != len(s.columns) {
			b.setError(ErrColumnValueMismatch)
			return
		}
		if ri > 0 {
			b.writeString(", ")
		}
		b.writeString("(")
		renderList(b, row)
		b.writeString(")")
	}

	s.renderTail(b)
}

// renderColumns writes the parenthesized column list, prefixed with a single
// leading space: " (col1, col2, ...)".
func (s *insertStmt) renderColumns(b *builder) {
	b.writeString(" (")
	for i, c := range s.columns {
		if i > 0 {
			b.writeString(", ")
		}
		b.writeIdentifier(c)
	}
	b.writeString(")")
}

func (s *insertStmt) renderTail(b *builder) {
	if s.upsert != nil {
		b.dialect.renderUpsert(b, s.upsert)
	}
	if s.returning != nil {
		s.returning.render(b)
	}
}

// InsertSetStep is the entry state after INSERT INTO.
type InsertSetStep interface {
	Columns(cols ...AnyField) InsertValuesStep
	Set(a Assignment) InsertSetMoreStep
	DefaultValues() InsertFinalStep
}

// InsertValuesStep accepts one or more value rows, or a SELECT statement whose
// rows are inserted ("INSERT INTO t (cols) SELECT ...").
type InsertValuesStep interface {
	InsertOnConflictStep
	Values(values ...any) InsertValuesStep
	// Select supplies the inserted rows from a subquery rather than literal
	// value rows. The source SELECT is rendered into the same builder as the
	// INSERT, so its bind arguments interleave correctly.
	Select(sub Subquery) InsertReturningStep
}

// InsertSetMoreStep accepts further column assignments.
type InsertSetMoreStep interface {
	InsertOnConflictStep
	Set(a Assignment) InsertSetMoreStep
}

// InsertOnConflictStep allows attaching conflict-resolution behavior.
type InsertOnConflictStep interface {
	InsertReturningStep
	OnConflict(cols ...AnyField) InsertConflictActionStep
	OnConflictDoNothing() InsertReturningStep
	OnDuplicateKeyUpdate(assignments ...Assignment) InsertReturningStep
}

// InsertConflictActionStep chooses the action for an ON CONFLICT target.
type InsertConflictActionStep interface {
	DoNothing() InsertReturningStep
	DoUpdateSet(assignments ...Assignment) InsertReturningStep
}

// InsertReturningStep allows a RETURNING clause before terminal execution.
type InsertReturningStep interface {
	InsertFinalStep
	Returning(cols ...AnyField) InsertFinalStep
}

// InsertFinalStep is the terminal state.
type InsertFinalStep interface {
	node
	SQL() (string, []any, error)
	SQLFor(d Dialect) (string, []any, error)
	Using(d Dialect) InsertFinalStep
	Execute(ctx context.Context, db Querier) (sql.Result, error)
}

// insertBuilder implements the entire INSERT step chain.
type insertBuilder struct {
	stmt    *insertStmt
	dialect Dialect
}

// InsertInto begins an INSERT into the given table.
func InsertInto(t Table) InsertSetStep {
	stmt := &insertStmt{}
	if isNilTable(t) {
		stmt.err = ErrNilTable
	} else {
		stmt.tableName = t.TableName()
	}
	return &insertBuilder{
		stmt:    stmt,
		dialect: Postgres(),
	}
}

func (b *insertBuilder) clone() *insertBuilder {
	return &insertBuilder{
		stmt:    b.stmt.clone(),
		dialect: b.dialect,
	}
}

func (b *insertBuilder) render(bld *builder) { b.stmt.render(bld) }

func (b *insertBuilder) Columns(cols ...AnyField) InsertValuesStep {
	cp := b.clone()
	for _, c := range cols {
		if isNilNode(c) {
			cp.stmt.err = ErrNilOperand
			return cp
		}
		cp.stmt.columns = append(cp.stmt.columns, c.Name())
	}
	return cp
}

func (b *insertBuilder) Values(values ...any) InsertValuesStep {
	cp := b.clone()
	row := make([]node, len(values))
	for i, v := range values {
		row[i] = bindOf(v)
	}
	prevLen := 0
	if cp.stmt.rows != nil {
		prevLen = cp.stmt.rows.len
	}
	cp.stmt.rows = &rowNode{prev: cp.stmt.rows, row: row, len: prevLen + 1}
	return cp
}

func (b *insertBuilder) Select(sub Subquery) InsertReturningStep {
	cp := b.clone()
	if isNilNode(sub) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	cp.stmt.source = sub
	return cp
}

func (b *insertBuilder) Set(a Assignment) InsertSetMoreStep {
	cp := b.clone()
	an, ok := a.(*assignmentNode)
	if !ok || an == nil {
		cp.stmt.err = ErrInvalidAssignment
		return cp
	}
	cp.stmt.columns = append(cp.stmt.columns, an.column)
	if cp.stmt.rows == nil {
		cp.stmt.rows = &rowNode{row: []node{an.val}, len: 1}
		return cp
	}
	row0 := append([]node(nil), cp.stmt.rows.row...)
	row0 = append(row0, an.val)
	cp.stmt.rows = &rowNode{prev: cp.stmt.rows.prev, row: row0, len: cp.stmt.rows.len}
	return cp
}

func (b *insertBuilder) DefaultValues() InsertFinalStep {
	cp := b.clone()
	cp.stmt.defaultValues = true
	return cp
}

func columnNames(cols []AnyField) ([]string, error) {
	names := make([]string, len(cols))
	for i, c := range cols {
		if isNilNode(c) {
			return nil, ErrNilOperand
		}
		names[i] = c.Name()
	}
	return names, nil
}

func (b *insertBuilder) OnConflict(cols ...AnyField) InsertConflictActionStep {
	cp := b.clone()
	names, err := columnNames(cols)
	if err != nil {
		cp.stmt.err = err
		return cp
	}
	cp.stmt.upsert = &upsertClause{conflictCols: names}
	return cp
}

func (b *insertBuilder) OnConflictDoNothing() InsertReturningStep {
	cp := b.clone()
	cp.stmt.upsert = &upsertClause{doNothing: true}
	return cp
}

func (b *insertBuilder) OnDuplicateKeyUpdate(assignments ...Assignment) InsertReturningStep {
	cp := b.clone()
	cp.stmt.upsert = &upsertClause{assignments: append([]Assignment(nil), assignments...)}
	return cp
}

func (b *insertBuilder) DoNothing() InsertReturningStep {
	cp := b.clone()
	if cp.stmt.upsert != nil {
		cp.stmt.upsert.doNothing = true
	}
	return cp
}

func (b *insertBuilder) DoUpdateSet(assignments ...Assignment) InsertReturningStep {
	cp := b.clone()
	if cp.stmt.upsert != nil {
		cp.stmt.upsert.assignments = append([]Assignment(nil), assignments...)
	}
	return cp
}

func (b *insertBuilder) Returning(cols ...AnyField) InsertFinalStep {
	cp := b.clone()
	cp.stmt.returning = newReturning(cols)
	return cp
}

func (b *insertBuilder) Using(d Dialect) InsertFinalStep {
	cp := b.clone()
	cp.dialect = d
	return cp
}

func (b *insertBuilder) SQL() (string, []any, error) { return b.SQLFor(b.dialect) }

func (b *insertBuilder) SQLFor(d Dialect) (string, []any, error) {
	bld := newBuilder(d)
	b.stmt.render(bld)
	return bld.result()
}

func (b *insertBuilder) Execute(ctx context.Context, db Querier) (sql.Result, error) {
	query, args, err := b.SQL()
	if err != nil {
		return nil, err
	}
	return db.ExecContext(ctx, query, args...)
}
