package gooq

import (
	"context"
	"database/sql"
	"errors"
)

// ErrUsingUnsupported is recorded when a DELETE ... USING clause is rendered for
// a dialect that does not support it (SQLite).
var ErrUsingUnsupported = errors.New("gooq: DELETE ... USING is not supported by this dialect")

// deleteStmt is the DELETE abstract syntax tree node.
type deleteStmt struct {
	with        *withClause
	tableSchema string
	tableName   string
	using       Table
	where       node
	returning   *returningClause
	err         error
}

func (s *deleteStmt) clone() *deleteStmt {
	if s == nil {
		return nil
	}
	cp := *s
	cp.with = s.with.clone()
	cp.returning = s.returning.clone()
	return &cp
}

func (s *deleteStmt) projectionFields() []node {
	if s == nil || s.returning == nil {
		return nil
	}
	out := make([]node, len(s.returning.fields))
	for i, f := range s.returning.fields {
		out[i] = f
	}
	return out
}

func (s *deleteStmt) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	if s.with != nil {
		s.with.render(b)
	}
	b.writeString("DELETE FROM ")
	b.writeTableRef(s.tableSchema, s.tableName)
	if s.using != nil {
		if !b.dialect.supportsDeleteUsing() {
			b.setError(ErrUsingUnsupported)
			return
		}
		b.writeString(" USING ")
		s.using.render(b)
	}
	if s.where != nil {
		b.writeString(" WHERE ")
		s.where.render(b)
	}
	if s.returning != nil {
		s.returning.render(b)
	}
}

// DeleteFinalStep is the terminal state of a DELETE statement.
type DeleteFinalStep struct {
	b *deleteBuilder
}

// DeleteReturningStep allows a RETURNING clause before terminal execution.
type DeleteReturningStep struct {
	DeleteFinalStep
}

// DeleteConditionStep allows extending the WHERE predicate.
type DeleteConditionStep struct {
	DeleteReturningStep
}

// DeleteWhereStep is the entry state after DELETE FROM table.
type DeleteWhereStep struct {
	DeleteReturningStep
}

func wrapDeleteFinal(b *deleteBuilder) DeleteFinalStep { return DeleteFinalStep{b: b} }
func wrapDeleteReturning(b *deleteBuilder) DeleteReturningStep {
	return DeleteReturningStep{DeleteFinalStep: wrapDeleteFinal(b)}
}
func wrapDeleteCondition(b *deleteBuilder) DeleteConditionStep {
	return DeleteConditionStep{DeleteReturningStep: wrapDeleteReturning(b)}
}
func wrapDeleteWhere(b *deleteBuilder) DeleteWhereStep {
	return DeleteWhereStep{DeleteReturningStep: wrapDeleteReturning(b)}
}

func nilDeleteBuilder() *deleteBuilder {
	return &deleteBuilder{stmt: &deleteStmt{err: ErrNilOperand}, dialect: Postgres()}
}

func (s DeleteFinalStep) builder() *deleteBuilder {
	if s.b == nil {
		return nilDeleteBuilder()
	}
	return s.b
}

func (s DeleteFinalStep) render(b *builder)                       { s.builder().render(b) }
func (s DeleteFinalStep) SQL() (string, []any, error)             { return s.builder().SQL() }
func (s DeleteFinalStep) SQLFor(d Dialect) (string, []any, error) { return s.builder().SQLFor(d) }
func (s DeleteFinalStep) boundDialect() Dialect                   { return s.builder().dialect }
func (s DeleteFinalStep) isDialectExplicit() bool                 { return s.builder().dialectExplicit }
func (s DeleteFinalStep) sqlForQuerier(q Querier) (string, []any, error) {
	return s.builder().sqlForQuerier(q)
}

// Using selects the dialect used by SQL and Execute.
func (s DeleteFinalStep) Using(d Dialect) DeleteFinalStep {
	return wrapDeleteFinal(s.builder().using(d))
}

// Execute runs the DELETE statement via ExecContext.
func (s DeleteFinalStep) Execute(ctx context.Context, db Querier) (sql.Result, error) {
	return s.builder().execute(ctx, db)
}

// Returning adds a dynamic RETURNING clause producing Record rows.
func (s DeleteReturningStep) Returning(cols ...AnyField) ReturningStep[Record] {
	return makeReturningDynamic(s.builder().attachReturning, cols)
}

// Returning1 adds a typed 1-column RETURNING clause.
func (s DeleteReturningStep) Returning1[T1 any](f1 SelectField[T1]) ReturningStep[Record1[T1]] {
	return makeReturning1(s.builder().attachReturning, f1)
}

// Returning2 adds a typed 2-column RETURNING clause.
func (s DeleteReturningStep) Returning2[T1, T2 any](f1 SelectField[T1], f2 SelectField[T2]) ReturningStep[Record2[T1, T2]] {
	return makeReturning2(s.builder().attachReturning, f1, f2)
}

// Returning3 adds a typed 3-column RETURNING clause.
func (s DeleteReturningStep) Returning3[T1, T2, T3 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3]) ReturningStep[Record3[T1, T2, T3]] {
	return makeReturning3(s.builder().attachReturning, f1, f2, f3)
}

// Returning4 adds a typed 4-column RETURNING clause.
func (s DeleteReturningStep) Returning4[T1, T2, T3, T4 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4]) ReturningStep[Record4[T1, T2, T3, T4]] {
	return makeReturning4(s.builder().attachReturning, f1, f2, f3, f4)
}

// Returning5 adds a typed 5-column RETURNING clause.
func (s DeleteReturningStep) Returning5[T1, T2, T3, T4, T5 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5]) ReturningStep[Record5[T1, T2, T3, T4, T5]] {
	return makeReturning5(s.builder().attachReturning, f1, f2, f3, f4, f5)
}

// Returning6 adds a typed 6-column RETURNING clause.
func (s DeleteReturningStep) Returning6[T1, T2, T3, T4, T5, T6 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5], f6 SelectField[T6]) ReturningStep[Record6[T1, T2, T3, T4, T5, T6]] {
	return makeReturning6(s.builder().attachReturning, f1, f2, f3, f4, f5, f6)
}

// And extends the WHERE predicate with a logical AND.
func (s DeleteConditionStep) And(c Condition) DeleteConditionStep {
	return wrapDeleteCondition(s.builder().whereBool("AND", c))
}

// Or extends the WHERE predicate with a logical OR.
func (s DeleteConditionStep) Or(c Condition) DeleteConditionStep {
	return wrapDeleteCondition(s.builder().whereBool("OR", c))
}

// UsingTable joins a further table into the DELETE through a USING clause.
func (s DeleteWhereStep) UsingTable(t Table) DeleteWhereStep {
	return wrapDeleteWhere(s.builder().usingTable(t))
}

// Where sets the WHERE predicate of the DELETE statement.
func (s DeleteWhereStep) Where(c Condition) DeleteConditionStep {
	return wrapDeleteCondition(s.builder().where(c))
}

type deleteBuilder struct {
	stmt            *deleteStmt
	dialect         Dialect
	dialectExplicit bool
}

// DeleteFrom begins a DELETE from the given table.
func DeleteFrom(t Table) DeleteWhereStep {
	stmt := &deleteStmt{}
	switch {
	case isNilTable(t):
		stmt.err = ErrNilTable
	case isNonWritableTable(t):
		stmt.err = ErrNonWritableTable
	default:
		stmt.tableSchema = tableSchemaOf(t)
		stmt.tableName = t.TableName()
	}
	return wrapDeleteWhere(&deleteBuilder{
		stmt:    stmt,
		dialect: Postgres(),
	})
}

func (b *deleteBuilder) clone() *deleteBuilder {
	return &deleteBuilder{
		stmt:            b.stmt.clone(),
		dialect:         b.dialect,
		dialectExplicit: b.dialectExplicit,
	}
}

func (b *deleteBuilder) render(bld *builder) { b.stmt.render(bld) }

func (b *deleteBuilder) usingTable(t Table) *deleteBuilder {
	cp := b.clone()
	if isNilTable(t) {
		cp.stmt.err = ErrNilTable
		return cp
	}
	cp.stmt.using = t
	return cp
}

func (b *deleteBuilder) where(c Condition) *deleteBuilder {
	cp := b.clone()
	if isNilNode(c) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	cp.stmt.where = c
	return cp
}

func (b *deleteBuilder) whereBool(op string, c Condition) *deleteBuilder {
	cp := b.clone()
	cp.stmt.where = combineBool(cp.stmt.where, op, c)
	return cp
}

func (b *deleteBuilder) attachReturning(cols []AnyField) (node, Dialect, bool) {
	cp := b.clone()
	cp.stmt.returning = newReturning(cols)
	return cp, cp.dialect, cp.dialectExplicit
}

func (b *deleteBuilder) using(d Dialect) *deleteBuilder {
	cp := b.clone()
	cp.dialect = d
	cp.dialectExplicit = d != nil
	return cp
}

func (b *deleteBuilder) SQL() (string, []any, error) { return b.SQLFor(b.dialect) }

func (b *deleteBuilder) SQLFor(d Dialect) (string, []any, error) {
	bld := newBuilder(d)
	b.stmt.render(bld)
	return bld.result()
}

func (b *deleteBuilder) sqlForQuerier(q Querier) (string, []any, error) {
	d, m := resolveDialectAndMapping(q, b.dialect, b.dialectExplicit)
	bld := newBuilderWithMapping(d, m)
	b.stmt.render(bld)
	return bld.result()
}

func (b *deleteBuilder) execute(ctx context.Context, db Querier) (sql.Result, error) {
	query, args, err := b.sqlForQuerier(db)
	if err != nil {
		return nil, err
	}
	return db.ExecContext(ctx, query, args...)
}
