package gooq

import (
	"context"
	"database/sql"
)

// updateStmt is the UPDATE abstract syntax tree node.
type updateStmt struct {
	tableName   string
	assignments []node
	// fromTable, when set, names a further table joined into the UPDATE through a
	// FROM clause ("UPDATE t SET ... FROM other WHERE ..."). PostgreSQL and
	// recent SQLite both support UPDATE ... FROM.
	fromTable string
	where     node
	returning *returningClause
	err       error
}

func (s *updateStmt) clone() *updateStmt {
	if s == nil {
		return nil
	}
	cp := *s
	cp.assignments = append([]node(nil), s.assignments...)
	cp.returning = s.returning.clone()
	return &cp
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
	b.writeString("UPDATE ")
	b.writeIdentifier(s.tableName)
	b.writeString(" SET ")
	renderList(b, s.assignments)
	if s.fromTable != "" {
		b.writeString(" FROM ")
		b.writeIdentifier(s.fromTable)
	}
	if s.where != nil {
		b.writeString(" WHERE ")
		s.where.render(b)
	}
	if s.returning != nil {
		s.returning.render(b)
	}
}

// UpdateSetStep is the entry state after UPDATE table.
type UpdateSetStep interface {
	Set(a Assignment) UpdateSetMoreStep
}

// UpdateSetMoreStep accepts further assignments, a FROM clause, or a WHERE
// clause.
type UpdateSetMoreStep interface {
	UpdateWhereStep
	Set(a Assignment) UpdateSetMoreStep
	// From joins a further table into the UPDATE through a FROM clause, rendered
	// before WHERE. Supported by PostgreSQL and recent SQLite.
	From(t Table) UpdateWhereStep
}

// UpdateWhereStep allows a WHERE clause or terminal execution.
type UpdateWhereStep interface {
	UpdateReturningStep
	Where(c Condition) UpdateConditionStep
}

// UpdateConditionStep allows extending the WHERE predicate.
type UpdateConditionStep interface {
	UpdateReturningStep
	And(c Condition) UpdateConditionStep
	Or(c Condition) UpdateConditionStep
}

// UpdateReturningStep allows a RETURNING clause before terminal execution.
type UpdateReturningStep interface {
	UpdateFinalStep
	Returning(cols ...AnyField) UpdateFinalStep
}

// UpdateFinalStep is the terminal state.
type UpdateFinalStep interface {
	node
	SQL() (string, []any, error)
	SQLFor(d Dialect) (string, []any, error)
	Using(d Dialect) UpdateFinalStep
	Execute(ctx context.Context, db Querier) (sql.Result, error)
}

// updateBuilder implements the entire UPDATE step chain.
type updateBuilder struct {
	stmt    *updateStmt
	dialect Dialect
}

// Update begins an UPDATE of the given table.
func Update(t Table) UpdateSetStep {
	stmt := &updateStmt{}
	if isNilTable(t) {
		stmt.err = ErrNilTable
	} else {
		stmt.tableName = t.TableName()
	}
	return &updateBuilder{
		stmt:    stmt,
		dialect: Postgres(),
	}
}

func (b *updateBuilder) clone() *updateBuilder {
	return &updateBuilder{
		stmt:    b.stmt.clone(),
		dialect: b.dialect,
	}
}

func (b *updateBuilder) render(bld *builder) { b.stmt.render(bld) }

func (b *updateBuilder) Set(a Assignment) UpdateSetMoreStep {
	cp := b.clone()
	if isNilNode(a) {
		cp.stmt.err = ErrInvalidAssignment
		return cp
	}
	cp.stmt.assignments = append(cp.stmt.assignments, a)
	return cp
}

func (b *updateBuilder) From(t Table) UpdateWhereStep {
	cp := b.clone()
	if isNilTable(t) {
		cp.stmt.err = ErrNilTable
		return cp
	}
	cp.stmt.fromTable = t.TableName()
	return cp
}

func (b *updateBuilder) Where(c Condition) UpdateConditionStep {
	cp := b.clone()
	if isNilNode(c) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	cp.stmt.where = c
	return cp
}

func (b *updateBuilder) whereBool(op string, c Condition) UpdateConditionStep {
	cp := b.clone()
	cp.stmt.where = combineBool(cp.stmt.where, op, c)
	return cp
}

func (b *updateBuilder) And(c Condition) UpdateConditionStep { return b.whereBool("AND", c) }
func (b *updateBuilder) Or(c Condition) UpdateConditionStep  { return b.whereBool("OR", c) }

func (b *updateBuilder) Returning(cols ...AnyField) UpdateFinalStep {
	cp := b.clone()
	cp.stmt.returning = newReturning(cols)
	return cp
}

func (b *updateBuilder) Using(d Dialect) UpdateFinalStep {
	cp := b.clone()
	cp.dialect = d
	return cp
}

func (b *updateBuilder) SQL() (string, []any, error) { return b.SQLFor(b.dialect) }

func (b *updateBuilder) SQLFor(d Dialect) (string, []any, error) {
	bld := newBuilder(d)
	b.stmt.render(bld)
	return bld.result()
}

func (b *updateBuilder) Execute(ctx context.Context, db Querier) (sql.Result, error) {
	query, args, err := b.SQL()
	if err != nil {
		return nil, err
	}
	return db.ExecContext(ctx, query, args...)
}
