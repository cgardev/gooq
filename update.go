package gooq

import (
	"context"
	"database/sql"
)

// updateStmt is the UPDATE abstract syntax tree node.
type updateStmt struct {
	with        *withClause
	tableSchema string
	tableName   string
	assignments []node
	from        Table
	where       node
	returning   *returningClause
	err         error
}

func (s *updateStmt) clone() *updateStmt {
	if s == nil {
		return nil
	}
	cp := *s
	cp.with = s.with.clone()
	cp.assignments = append([]node(nil), s.assignments...)
	cp.returning = s.returning.clone()
	return &cp
}

func (s *updateStmt) projectionFields() []node {
	if s == nil || s.returning == nil {
		return nil
	}
	out := make([]node, len(s.returning.fields))
	for i, f := range s.returning.fields {
		out[i] = f
	}
	return out
}

func (s *updateStmt) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	if len(s.assignments) == 0 {
		b.setError(ErrInvalidAssignment)
		return
	}
	if s.with != nil {
		s.with.render(b)
	}
	b.writeString("UPDATE ")
	b.writeTableRef(s.tableSchema, s.tableName)
	b.writeString(" SET ")
	renderList(b, s.assignments)
	if s.from != nil {
		b.writeString(" FROM ")
		s.from.render(b)
	}
	if s.where != nil {
		b.writeString(" WHERE ")
		s.where.render(b)
	}
	if s.returning != nil {
		s.returning.render(b)
	}
}

// UpdateFinalStep is the terminal state of an UPDATE statement.
type UpdateFinalStep struct {
	b *updateBuilder
}

// UpdateReturningStep allows a RETURNING clause before terminal execution.
type UpdateReturningStep struct {
	UpdateFinalStep
}

// UpdateConditionStep allows extending the WHERE predicate.
type UpdateConditionStep struct {
	UpdateReturningStep
}

// UpdateWhereStep allows a WHERE clause or terminal execution.
type UpdateWhereStep struct {
	UpdateReturningStep
}

// UpdateSetMoreStep accepts further assignments, a FROM clause, or a WHERE
// clause.
type UpdateSetMoreStep struct {
	UpdateWhereStep
}

// UpdateSetStep is the entry state after UPDATE table.
type UpdateSetStep struct {
	b *updateBuilder
}

func wrapUpdateFinal(b *updateBuilder) UpdateFinalStep { return UpdateFinalStep{b: b} }
func wrapUpdateReturning(b *updateBuilder) UpdateReturningStep {
	return UpdateReturningStep{UpdateFinalStep: wrapUpdateFinal(b)}
}
func wrapUpdateCondition(b *updateBuilder) UpdateConditionStep {
	return UpdateConditionStep{UpdateReturningStep: wrapUpdateReturning(b)}
}
func wrapUpdateWhere(b *updateBuilder) UpdateWhereStep {
	return UpdateWhereStep{UpdateReturningStep: wrapUpdateReturning(b)}
}
func wrapUpdateSetMore(b *updateBuilder) UpdateSetMoreStep {
	return UpdateSetMoreStep{UpdateWhereStep: wrapUpdateWhere(b)}
}
func wrapUpdateSet(b *updateBuilder) UpdateSetStep { return UpdateSetStep{b: b} }

func nilUpdateBuilder() *updateBuilder {
	return &updateBuilder{stmt: &updateStmt{err: ErrNilOperand}, dialect: Postgres()}
}

func (s UpdateFinalStep) builder() *updateBuilder {
	if s.b == nil {
		return nilUpdateBuilder()
	}
	return s.b
}

func (s UpdateFinalStep) render(b *builder)                       { s.builder().render(b) }
func (s UpdateFinalStep) SQL() (string, []any, error)             { return s.builder().SQL() }
func (s UpdateFinalStep) SQLFor(d Dialect) (string, []any, error) { return s.builder().SQLFor(d) }
func (s UpdateFinalStep) boundDialect() Dialect                   { return s.builder().dialect }
func (s UpdateFinalStep) isDialectExplicit() bool                 { return s.builder().dialectExplicit }
func (s UpdateFinalStep) sqlForQuerier(q Querier) (string, []any, error) {
	return s.builder().sqlForQuerier(q)
}

// Using selects the dialect used by SQL and Execute.
func (s UpdateFinalStep) Using(d Dialect) UpdateFinalStep {
	return wrapUpdateFinal(s.builder().using(d))
}

// Execute runs the UPDATE statement via ExecContext.
func (s UpdateFinalStep) Execute(ctx context.Context, db Querier) (sql.Result, error) {
	return s.builder().execute(ctx, db)
}

// Returning adds a dynamic RETURNING clause producing Record rows.
func (s UpdateReturningStep) Returning(cols ...AnyField) ReturningStep[Record] {
	return makeReturningDynamic(s.builder().attachReturning, cols)
}

// Returning1 adds a typed 1-column RETURNING clause.
func (s UpdateReturningStep) Returning1[T1 any](f1 SelectField[T1]) ReturningStep[Record1[T1]] {
	return makeReturning1(s.builder().attachReturning, f1)
}

// Returning2 adds a typed 2-column RETURNING clause.
func (s UpdateReturningStep) Returning2[T1, T2 any](f1 SelectField[T1], f2 SelectField[T2]) ReturningStep[Record2[T1, T2]] {
	return makeReturning2(s.builder().attachReturning, f1, f2)
}

// Returning3 adds a typed 3-column RETURNING clause.
func (s UpdateReturningStep) Returning3[T1, T2, T3 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3]) ReturningStep[Record3[T1, T2, T3]] {
	return makeReturning3(s.builder().attachReturning, f1, f2, f3)
}

// Returning4 adds a typed 4-column RETURNING clause.
func (s UpdateReturningStep) Returning4[T1, T2, T3, T4 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4]) ReturningStep[Record4[T1, T2, T3, T4]] {
	return makeReturning4(s.builder().attachReturning, f1, f2, f3, f4)
}

// Returning5 adds a typed 5-column RETURNING clause.
func (s UpdateReturningStep) Returning5[T1, T2, T3, T4, T5 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5]) ReturningStep[Record5[T1, T2, T3, T4, T5]] {
	return makeReturning5(s.builder().attachReturning, f1, f2, f3, f4, f5)
}

// Returning6 adds a typed 6-column RETURNING clause.
func (s UpdateReturningStep) Returning6[T1, T2, T3, T4, T5, T6 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5], f6 SelectField[T6]) ReturningStep[Record6[T1, T2, T3, T4, T5, T6]] {
	return makeReturning6(s.builder().attachReturning, f1, f2, f3, f4, f5, f6)
}

// And extends the WHERE predicate with a logical AND.
func (s UpdateConditionStep) And(c Condition) UpdateConditionStep {
	return wrapUpdateCondition(s.builder().whereBool("AND", c))
}

// Or extends the WHERE predicate with a logical OR.
func (s UpdateConditionStep) Or(c Condition) UpdateConditionStep {
	return wrapUpdateCondition(s.builder().whereBool("OR", c))
}

// Where sets the WHERE predicate of the UPDATE statement.
func (s UpdateWhereStep) Where(c Condition) UpdateConditionStep {
	return wrapUpdateCondition(s.builder().where(c))
}

// Set appends another column assignment.
func (s UpdateSetMoreStep) Set(a Assignment) UpdateSetMoreStep {
	return wrapUpdateSetMore(s.builder().set(a))
}

// From joins a further table into the UPDATE through a FROM clause.
func (s UpdateSetMoreStep) From(t Table) UpdateWhereStep {
	return wrapUpdateWhere(s.builder().from(t))
}

// Set sets the first column assignment on the UPDATE statement.
func (s UpdateSetStep) Set(a Assignment) UpdateSetMoreStep {
	if s.b == nil {
		return wrapUpdateSetMore(nilUpdateBuilder())
	}
	return wrapUpdateSetMore(s.b.set(a))
}

type updateBuilder struct {
	stmt            *updateStmt
	dialect         Dialect
	dialectExplicit bool
}

// Update begins an UPDATE of the given table.
func Update(t Table) UpdateSetStep {
	stmt := &updateStmt{}
	switch {
	case isNilTable(t):
		stmt.err = ErrNilTable
	case isNonWritableTable(t):
		stmt.err = ErrNonWritableTable
	default:
		stmt.tableSchema = tableSchemaOf(t)
		stmt.tableName = t.TableName()
	}
	return wrapUpdateSet(&updateBuilder{
		stmt:    stmt,
		dialect: Postgres(),
	})
}

func (b *updateBuilder) clone() *updateBuilder {
	return &updateBuilder{
		stmt:            b.stmt.clone(),
		dialect:         b.dialect,
		dialectExplicit: b.dialectExplicit,
	}
}

func (b *updateBuilder) render(bld *builder) { b.stmt.render(bld) }

func (b *updateBuilder) set(a Assignment) *updateBuilder {
	cp := b.clone()
	if isNilNode(a) {
		cp.stmt.err = ErrInvalidAssignment
		return cp
	}
	cp.stmt.assignments = append(cp.stmt.assignments, a)
	return cp
}

func (b *updateBuilder) from(t Table) *updateBuilder {
	cp := b.clone()
	if isNilTable(t) {
		cp.stmt.err = ErrNilTable
		return cp
	}
	cp.stmt.from = t
	return cp
}

func (b *updateBuilder) where(c Condition) *updateBuilder {
	cp := b.clone()
	if isNilNode(c) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	cp.stmt.where = c
	return cp
}

func (b *updateBuilder) whereBool(op string, c Condition) *updateBuilder {
	cp := b.clone()
	cp.stmt.where = combineBool(cp.stmt.where, op, c)
	return cp
}

func (b *updateBuilder) attachReturning(cols []AnyField) (node, Dialect, bool) {
	cp := b.clone()
	cp.stmt.returning = newReturning(cols)
	return cp, cp.dialect, cp.dialectExplicit
}

func (b *updateBuilder) using(d Dialect) *updateBuilder {
	cp := b.clone()
	cp.dialect = d
	cp.dialectExplicit = d != nil
	return cp
}

func (b *updateBuilder) SQL() (string, []any, error) { return b.SQLFor(b.dialect) }

func (b *updateBuilder) SQLFor(d Dialect) (string, []any, error) {
	bld := newBuilder(d)
	b.stmt.render(bld)
	return bld.result()
}

func (b *updateBuilder) sqlForQuerier(q Querier) (string, []any, error) {
	d, m := resolveDialectAndMapping(q, b.dialect, b.dialectExplicit)
	bld := newBuilderWithMapping(d, m)
	b.stmt.render(bld)
	return bld.result()
}

func (b *updateBuilder) execute(ctx context.Context, db Querier) (sql.Result, error) {
	query, args, err := b.sqlForQuerier(db)
	if err != nil {
		return nil, err
	}
	return db.ExecContext(ctx, query, args...)
}
