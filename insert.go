package gooq

import (
	"context"
	"database/sql"
)

// upsertClause is the conflict-resolution tail of an INSERT statement.
type upsertClause struct {
	conflictCols   []string
	constraintName string
	targetWhere    node
	doNothing      bool
	assignments    []Assignment
	updateWhere    node
	err            error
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

// returningClause renders a RETURNING projection, preserving expressions and
// aliases while rendering bare table columns unqualified for portability. An
// empty field list renders RETURNING *.
type returningClause struct {
	fields []node
	err    error
}

func (r *returningClause) clone() *returningClause {
	if r == nil {
		return nil
	}
	return &returningClause{
		fields: append([]node(nil), r.fields...),
		err:    r.err,
	}
}

func unwrapAllExpr(item node) node {
	cur := item
	for cur != nil {
		u, ok := cur.(exprUnwrapper)
		if !ok {
			return cur
		}
		next := u.unwrapExpr()
		if next == cur {
			return cur
		}
		cur = next
	}
	return cur
}

func renderReturningItem(b *builder, item node) {
	inner := unwrapAllExpr(item)
	if col, ok := inner.(*columnNode); ok {
		b.writeIdentifier(col.name)
		return
	}
	if alias, ok := inner.(*aliasNode); ok {
		if col, ok := unwrapAllExpr(alias.inner).(*columnNode); ok {
			b.writeIdentifier(col.name)
			b.writeString(" AS ")
			b.writeIdentifier(alias.alias)
			return
		}
	}
	renderProjectionItem(b, item)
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
	if len(r.fields) == 0 {
		b.writeString("*")
		return
	}
	for i, f := range r.fields {
		if i > 0 {
			b.writeString(", ")
		}
		renderReturningItem(b, f)
	}
}

func newReturning(cols []AnyField) *returningClause {
	rc := &returningClause{}
	for _, c := range cols {
		if isNilNode(c) {
			rc.err = ErrNilOperand
			return rc
		}
		rc.fields = append(rc.fields, c)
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
	with          *withClause
	tableSchema   string
	tableName     string
	columns       []string
	colFields     []AnyField
	rows          *rowNode
	defaultValues bool
	source        Subquery
	upsert        *upsertClause
	returning     *returningClause
	err           error
}

func (s *insertStmt) clone() *insertStmt {
	if s == nil {
		return nil
	}
	cp := *s
	cp.with = s.with.clone()
	cp.columns = append([]string(nil), s.columns...)
	cp.colFields = append([]AnyField(nil), s.colFields...)
	cp.upsert = s.upsert.clone()
	cp.returning = s.returning.clone()
	return &cp
}

func (s *insertStmt) projectionFields() []node {
	if s == nil || s.returning == nil {
		return nil
	}
	out := make([]node, len(s.returning.fields))
	for i, f := range s.returning.fields {
		out[i] = f
	}
	return out
}

func (s *insertStmt) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	if s.with != nil {
		s.with.render(b)
	}
	b.writeString("INSERT INTO ")
	b.writeTableRef(s.tableSchema, s.tableName)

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

// Concrete INSERT step structs encode legal clause order while supporting Go
// 1.27 generic methods directly on each step.

// InsertFinalStep is the terminal state of an INSERT statement.
type InsertFinalStep struct {
	b *insertBuilder
}

// InsertReturningStep allows a RETURNING clause before terminal execution.
type InsertReturningStep struct {
	InsertFinalStep
}

// InsertOnConflictStep allows attaching conflict-resolution behavior.
type InsertOnConflictStep struct {
	InsertReturningStep
}

// InsertConflictActionStep chooses the action for an ON CONFLICT target.
type InsertConflictActionStep struct {
	b *insertBuilder
}

// InsertConflictTargetStep allows attaching a partial-index WHERE predicate to
// an ON CONFLICT (cols...) target before choosing DO NOTHING or DO UPDATE.
type InsertConflictTargetStep struct {
	InsertConflictActionStep
}

// InsertConflictUpdateStep allows chaining additional Set assignments or a
// DO UPDATE ... WHERE filter before RETURNING or execution.
type InsertConflictUpdateStep struct {
	InsertReturningStep
}

// InsertSetMoreStep accepts further column assignments.
type InsertSetMoreStep struct {
	InsertOnConflictStep
}

// InsertValuesStep accepts value rows or a source SELECT statement.
type InsertValuesStep struct {
	InsertOnConflictStep
}

// InsertSetStep is the entry state after INSERT INTO.
type InsertSetStep struct {
	b *insertBuilder
}

func wrapInsertFinal(b *insertBuilder) InsertFinalStep { return InsertFinalStep{b: b} }
func wrapInsertReturning(b *insertBuilder) InsertReturningStep {
	return InsertReturningStep{InsertFinalStep: wrapInsertFinal(b)}
}
func wrapInsertOnConflict(b *insertBuilder) InsertOnConflictStep {
	return InsertOnConflictStep{InsertReturningStep: wrapInsertReturning(b)}
}
func wrapInsertConflictAction(b *insertBuilder) InsertConflictActionStep {
	return InsertConflictActionStep{b: b}
}
func wrapInsertConflictTarget(b *insertBuilder) InsertConflictTargetStep {
	return InsertConflictTargetStep{InsertConflictActionStep: wrapInsertConflictAction(b)}
}
func wrapInsertConflictUpdate(b *insertBuilder) InsertConflictUpdateStep {
	return InsertConflictUpdateStep{InsertReturningStep: wrapInsertReturning(b)}
}
func wrapInsertSetMore(b *insertBuilder) InsertSetMoreStep {
	return InsertSetMoreStep{InsertOnConflictStep: wrapInsertOnConflict(b)}
}
func wrapInsertValues(b *insertBuilder) InsertValuesStep {
	return InsertValuesStep{InsertOnConflictStep: wrapInsertOnConflict(b)}
}
func wrapInsertSet(b *insertBuilder) InsertSetStep { return InsertSetStep{b: b} }

func nilInsertBuilder() *insertBuilder {
	return &insertBuilder{stmt: &insertStmt{err: ErrNilOperand}, dialect: Postgres()}
}

func (s InsertFinalStep) builder() *insertBuilder {
	if s.b == nil {
		return nilInsertBuilder()
	}
	return s.b
}

func (s InsertFinalStep) render(b *builder)                       { s.builder().render(b) }
func (s InsertFinalStep) SQL() (string, []any, error)             { return s.builder().SQL() }
func (s InsertFinalStep) SQLFor(d Dialect) (string, []any, error) { return s.builder().SQLFor(d) }
func (s InsertFinalStep) boundDialect() Dialect                   { return s.builder().dialect }
func (s InsertFinalStep) isDialectExplicit() bool                 { return s.builder().dialectExplicit }
func (s InsertFinalStep) sqlForQuerier(q Querier) (string, []any, error) {
	return s.builder().sqlForQuerier(q)
}

// Using selects the dialect used by SQL and Execute.
func (s InsertFinalStep) Using(d Dialect) InsertFinalStep {
	return wrapInsertFinal(s.builder().using(d))
}

// Execute runs the INSERT statement via ExecContext.
func (s InsertFinalStep) Execute(ctx context.Context, db Querier) (sql.Result, error) {
	return s.builder().execute(ctx, db)
}

// Returning adds a dynamic RETURNING clause producing Record rows.
func (s InsertReturningStep) Returning(cols ...AnyField) ReturningStep[Record] {
	return makeReturningDynamic(s.builder().attachReturning, cols)
}

// Returning1 adds a typed 1-column RETURNING clause.
func (s InsertReturningStep) Returning1[T1 any](f1 SelectField[T1]) ReturningStep[Record1[T1]] {
	return makeReturning1(s.builder().attachReturning, f1)
}

// Returning2 adds a typed 2-column RETURNING clause.
func (s InsertReturningStep) Returning2[T1, T2 any](f1 SelectField[T1], f2 SelectField[T2]) ReturningStep[Record2[T1, T2]] {
	return makeReturning2(s.builder().attachReturning, f1, f2)
}

// Returning3 adds a typed 3-column RETURNING clause.
func (s InsertReturningStep) Returning3[T1, T2, T3 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3]) ReturningStep[Record3[T1, T2, T3]] {
	return makeReturning3(s.builder().attachReturning, f1, f2, f3)
}

// Returning4 adds a typed 4-column RETURNING clause.
func (s InsertReturningStep) Returning4[T1, T2, T3, T4 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4]) ReturningStep[Record4[T1, T2, T3, T4]] {
	return makeReturning4(s.builder().attachReturning, f1, f2, f3, f4)
}

// Returning5 adds a typed 5-column RETURNING clause.
func (s InsertReturningStep) Returning5[T1, T2, T3, T4, T5 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5]) ReturningStep[Record5[T1, T2, T3, T4, T5]] {
	return makeReturning5(s.builder().attachReturning, f1, f2, f3, f4, f5)
}

// Returning6 adds a typed 6-column RETURNING clause.
func (s InsertReturningStep) Returning6[T1, T2, T3, T4, T5, T6 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5], f6 SelectField[T6]) ReturningStep[Record6[T1, T2, T3, T4, T5, T6]] {
	return makeReturning6(s.builder().attachReturning, f1, f2, f3, f4, f5, f6)
}

// OnConflict specifies the conflict target columns for an upsert clause.
func (s InsertOnConflictStep) OnConflict(cols ...AnyField) InsertConflictTargetStep {
	return wrapInsertConflictTarget(s.builder().onConflict(cols))
}

// OnConflictOnConstraint targets a named unique or exclusion constraint
// (PostgreSQL only; SQLite records ErrConflictConstraintUnsupported).
func (s InsertOnConflictStep) OnConflictOnConstraint(name string) InsertConflictActionStep {
	return wrapInsertConflictAction(s.builder().onConflictOnConstraint(name))
}

// OnConflictDoNothing adds ON CONFLICT DO NOTHING.
func (s InsertOnConflictStep) OnConflictDoNothing() InsertReturningStep {
	return wrapInsertReturning(s.builder().onConflictDoNothing())
}

// OnDuplicateKeyUpdate adds ON CONFLICT DO UPDATE SET ... without explicit
// target columns (valid on SQLite; PostgreSQL requires OnConflict columns).
func (s InsertOnConflictStep) OnDuplicateKeyUpdate(assignments ...Assignment) InsertReturningStep {
	return wrapInsertReturning(s.builder().onDuplicateKeyUpdate(assignments))
}

// Where adds a partial-index predicate to an ON CONFLICT (cols...) target.
// Both PostgreSQL and SQLite require partial-index predicates to match the
// index definition without opaque bind parameters for constant comparisons;
// IS NULL / IS NOT NULL and RawCondition predicates match directly.
func (s InsertConflictTargetStep) Where(c Condition) InsertConflictActionStep {
	if s.b == nil {
		return wrapInsertConflictAction(nilInsertBuilder())
	}
	return wrapInsertConflictAction(s.b.conflictTargetWhere(c))
}

// DoNothing completes an ON CONFLICT clause with DO NOTHING.
func (s InsertConflictActionStep) DoNothing() InsertReturningStep {
	if s.b == nil {
		return wrapInsertReturning(nilInsertBuilder())
	}
	return wrapInsertReturning(s.b.doNothing())
}

// DoUpdateSet completes an ON CONFLICT clause with DO UPDATE SET.
func (s InsertConflictActionStep) DoUpdateSet(assignments ...Assignment) InsertConflictUpdateStep {
	if s.b == nil {
		return wrapInsertConflictUpdate(nilInsertBuilder())
	}
	return wrapInsertConflictUpdate(s.b.doUpdateSet(assignments))
}

// Set appends another assignment to the DO UPDATE SET list.
func (s InsertConflictUpdateStep) Set(a Assignment) InsertConflictUpdateStep {
	return wrapInsertConflictUpdate(s.builder().conflictUpdateSet(a))
}

// Where adds a WHERE predicate to the DO UPDATE SET clause.
func (s InsertConflictUpdateStep) Where(c Condition) InsertReturningStep {
	return wrapInsertReturning(s.builder().conflictUpdateWhere(c))
}

// Set appends a column assignment in INSERT ... SET style.
func (s InsertSetMoreStep) Set(a Assignment) InsertSetMoreStep {
	return wrapInsertSetMore(s.builder().set(a))
}

// Values appends a row of values matching the declared INSERT column list.
func (s InsertValuesStep) Values(values ...any) InsertValuesStep {
	return wrapInsertValues(s.builder().values(values))
}

// Select supplies inserted rows from a subquery rather than literal values.
func (s InsertValuesStep) Select(sub Subquery) InsertReturningStep {
	return wrapInsertReturning(s.builder().selectSource(sub))
}

func (s InsertSetStep) builder() *insertBuilder {
	if s.b == nil {
		return nilInsertBuilder()
	}
	return s.b
}

// Columns declares the target column list for a VALUES or SELECT insert.
func (s InsertSetStep) Columns(cols ...AnyField) InsertValuesStep {
	return wrapInsertValues(s.builder().columns(cols))
}

// Set begins an INSERT using column assignments.
func (s InsertSetStep) Set(a Assignment) InsertSetMoreStep {
	return wrapInsertSetMore(s.builder().set(a))
}

// DefaultValues emits INSERT INTO table DEFAULT VALUES.
func (s InsertSetStep) DefaultValues() InsertReturningStep {
	return wrapInsertReturning(s.builder().defaultValues())
}

// insertBuilder implements the copy-on-write state for INSERT statements.
type insertBuilder struct {
	stmt            *insertStmt
	dialect         Dialect
	dialectExplicit bool
}

// InsertInto begins an INSERT into the given table.
func InsertInto(t Table) InsertSetStep {
	stmt := &insertStmt{}
	switch {
	case isNilTable(t):
		stmt.err = ErrNilTable
	case isNonWritableTable(t):
		stmt.err = ErrNonWritableTable
	default:
		stmt.tableSchema = tableSchemaOf(t)
		stmt.tableName = t.TableName()
	}
	return wrapInsertSet(&insertBuilder{
		stmt:    stmt,
		dialect: Postgres(),
	})
}

func (b *insertBuilder) clone() *insertBuilder {
	return &insertBuilder{
		stmt:            b.stmt.clone(),
		dialect:         b.dialect,
		dialectExplicit: b.dialectExplicit,
	}
}

func (b *insertBuilder) render(bld *builder) { b.stmt.render(bld) }

func (b *insertBuilder) columns(cols []AnyField) *insertBuilder {
	cp := b.clone()
	for _, c := range cols {
		if isNilNode(c) {
			cp.stmt.err = ErrNilOperand
			return cp
		}
		cp.stmt.columns = append(cp.stmt.columns, c.Name())
		cp.stmt.colFields = append(cp.stmt.colFields, c)
	}
	return cp
}

func (b *insertBuilder) values(values []any) *insertBuilder {
	cp := b.clone()
	if cp.stmt.source != nil {
		cp.stmt.err = ErrConflictingInsertSource
		return cp
	}
	row := make([]node, len(values))
	for i, v := range values {
		if i < len(cp.stmt.colFields) {
			if fb, ok := cp.stmt.colFields[i].(fieldBinder); ok {
				row[i] = fb.bindValue(v)
				continue
			}
		}
		row[i] = bindOf(v)
	}
	prevLen := 0
	if cp.stmt.rows != nil {
		prevLen = cp.stmt.rows.len
	}
	cp.stmt.rows = &rowNode{prev: cp.stmt.rows, row: row, len: prevLen + 1}
	return cp
}

func (b *insertBuilder) selectSource(sub Subquery) *insertBuilder {
	cp := b.clone()
	if cp.stmt.rows != nil {
		cp.stmt.err = ErrConflictingInsertSource
		return cp
	}
	if isNilNode(sub) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	cp.stmt.source = sub
	return cp
}

func (b *insertBuilder) set(a Assignment) *insertBuilder {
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

func (b *insertBuilder) defaultValues() *insertBuilder {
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

func (b *insertBuilder) onConflict(cols []AnyField) *insertBuilder {
	cp := b.clone()
	names, err := columnNames(cols)
	if err != nil {
		cp.stmt.err = err
		return cp
	}
	cp.stmt.upsert = &upsertClause{conflictCols: names}
	return cp
}

func (b *insertBuilder) onConflictOnConstraint(name string) *insertBuilder {
	cp := b.clone()
	if name == "" {
		cp.stmt.upsert = &upsertClause{err: ErrNilOperand}
		return cp
	}
	cp.stmt.upsert = &upsertClause{constraintName: name}
	return cp
}

func (b *insertBuilder) conflictTargetWhere(c Condition) *insertBuilder {
	cp := b.clone()
	if cp.stmt.upsert == nil {
		cp.stmt.upsert = &upsertClause{err: ErrNilOperand}
		return cp
	}
	if isNilNode(c) {
		cp.stmt.upsert.err = ErrNilOperand
		return cp
	}
	cp.stmt.upsert.targetWhere = c
	return cp
}

func (b *insertBuilder) onConflictDoNothing() *insertBuilder {
	cp := b.clone()
	cp.stmt.upsert = &upsertClause{doNothing: true}
	return cp
}

func (b *insertBuilder) onDuplicateKeyUpdate(assignments []Assignment) *insertBuilder {
	cp := b.clone()
	cp.stmt.upsert = &upsertClause{assignments: append([]Assignment(nil), assignments...)}
	return cp
}

func (b *insertBuilder) doNothing() *insertBuilder {
	cp := b.clone()
	if cp.stmt.upsert != nil {
		cp.stmt.upsert.doNothing = true
	}
	return cp
}

func (b *insertBuilder) doUpdateSet(assignments []Assignment) *insertBuilder {
	cp := b.clone()
	if cp.stmt.upsert != nil {
		cp.stmt.upsert.assignments = append([]Assignment(nil), assignments...)
	}
	return cp
}

func (b *insertBuilder) conflictUpdateSet(a Assignment) *insertBuilder {
	cp := b.clone()
	if cp.stmt.upsert == nil {
		cp.stmt.upsert = &upsertClause{err: ErrInvalidAssignment}
		return cp
	}
	if isNilNode(a) {
		cp.stmt.upsert.err = ErrInvalidAssignment
		return cp
	}
	cp.stmt.upsert.assignments = append(cp.stmt.upsert.assignments, a)
	return cp
}

func (b *insertBuilder) conflictUpdateWhere(c Condition) *insertBuilder {
	cp := b.clone()
	if cp.stmt.upsert == nil {
		cp.stmt.upsert = &upsertClause{err: ErrNilOperand}
		return cp
	}
	if isNilNode(c) {
		cp.stmt.upsert.err = ErrNilOperand
		return cp
	}
	cp.stmt.upsert.updateWhere = c
	return cp
}

func (b *insertBuilder) attachReturning(cols []AnyField) (node, Dialect, bool) {
	cp := b.clone()
	cp.stmt.returning = newReturning(cols)
	return cp, cp.dialect, cp.dialectExplicit
}

func (b *insertBuilder) using(d Dialect) *insertBuilder {
	cp := b.clone()
	cp.dialect = d
	cp.dialectExplicit = d != nil
	return cp
}

func (b *insertBuilder) SQL() (string, []any, error) { return b.SQLFor(b.dialect) }

func (b *insertBuilder) SQLFor(d Dialect) (string, []any, error) {
	bld := newBuilder(d)
	b.stmt.render(bld)
	return bld.result()
}

func (b *insertBuilder) sqlForQuerier(q Querier) (string, []any, error) {
	d, m := resolveDialectAndMapping(q, b.dialect, b.dialectExplicit)
	bld := newBuilderWithMapping(d, m)
	b.stmt.render(bld)
	return bld.result()
}

func (b *insertBuilder) execute(ctx context.Context, db Querier) (sql.Result, error) {
	query, args, err := b.sqlForQuerier(db)
	if err != nil {
		return nil, err
	}
	return db.ExecContext(ctx, query, args...)
}
