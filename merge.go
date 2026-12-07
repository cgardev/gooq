package gooq

import (
	"context"
	"database/sql"
)

type mergeClauseKind int

const (
	mergeMatchedUpdate mergeClauseKind = iota + 1
	mergeMatchedDelete
	mergeMatchedDoNothing
	mergeNotMatchedInsert
	mergeNotMatchedDoNothing
	mergeNotMatchedBySourceUpdate
	mergeNotMatchedBySourceDelete
	mergeNotMatchedBySourceDoNothing
)

type mergeWhenClause struct {
	kind        mergeClauseKind
	cond        node
	assignments []node
	columns     []string
	values      []node
	err         error
}

func (c mergeWhenClause) render(b *builder) {
	if c.err != nil {
		b.setError(c.err)
		return
	}
	b.writeString(" WHEN ")
	switch c.kind {
	case mergeMatchedUpdate, mergeMatchedDelete, mergeMatchedDoNothing:
		b.writeString("MATCHED")
	case mergeNotMatchedInsert, mergeNotMatchedDoNothing:
		b.writeString("NOT MATCHED")
	case mergeNotMatchedBySourceUpdate, mergeNotMatchedBySourceDelete, mergeNotMatchedBySourceDoNothing:
		b.writeString("NOT MATCHED BY SOURCE")
	}
	if c.cond != nil {
		b.writeString(" AND ")
		c.cond.render(b)
	}
	b.writeString(" THEN ")
	c.renderAction(b)
}

func (c mergeWhenClause) renderAction(b *builder) {
	switch c.kind {
	case mergeMatchedUpdate, mergeNotMatchedBySourceUpdate:
		b.writeString("UPDATE SET ")
		renderList(b, c.assignments)
	case mergeMatchedDelete, mergeNotMatchedBySourceDelete:
		b.writeString("DELETE")
	case mergeMatchedDoNothing, mergeNotMatchedDoNothing, mergeNotMatchedBySourceDoNothing:
		b.writeString("DO NOTHING")
	case mergeNotMatchedInsert:
		b.writeString("INSERT (")
		for i, col := range c.columns {
			if i > 0 {
				b.writeString(", ")
			}
			b.writeIdentifier(col)
		}
		b.writeString(") VALUES (")
		renderList(b, c.values)
		b.writeString(")")
	}
}

type mergeStmt struct {
	with      *withClause
	target    Table
	source    Table
	on        node
	clauses   []mergeWhenClause
	returning *returningClause
	err       error
}

func (s *mergeStmt) clone() *mergeStmt {
	if s == nil {
		return nil
	}
	cp := *s
	cp.with = s.with.clone()
	cp.clauses = append([]mergeWhenClause(nil), s.clauses...)
	cp.returning = s.returning.clone()
	return &cp
}

func (s *mergeStmt) projectionFields() []node {
	if s == nil || s.returning == nil {
		return nil
	}
	return append([]node(nil), s.returning.fields...)
}

func (s *mergeStmt) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	if b.dialect.Name() != "postgres" {
		b.setError(ErrMergeUnsupported)
		return
	}
	if isNilTable(s.target) || isNilTable(s.source) {
		b.setError(ErrNilTable)
		return
	}
	if isNilNode(s.on) {
		b.setError(ErrNilOperand)
		return
	}
	if len(s.clauses) == 0 {
		b.setError(ErrEmptyMerge)
		return
	}
	if s.with != nil {
		s.with.render(b)
	}
	b.writeString("MERGE INTO ")
	s.target.render(b)
	b.writeString(" USING ")
	s.source.render(b)
	b.writeString(" ON ")
	s.on.render(b)
	for _, cl := range s.clauses {
		cl.render(b)
	}
	if s.returning != nil {
		renderMergeReturning(b, s.returning)
	}
}

// renderMergeReturning preserves table qualifiers on columns so PostgreSQL 17+
// MERGE ... RETURNING can project target and source columns without ambiguity.
func renderMergeReturning(b *builder, r *returningClause) {
	if r.err != nil {
		b.setError(r.err)
		return
	}
	b.writeString(" RETURNING ")
	if len(r.fields) == 0 {
		b.writeString("*")
		return
	}
	renderProjectionList(b, r.fields)
}

type mergeBuilder struct {
	stmt            *mergeStmt
	dialect         Dialect
	dialectExplicit bool
}

func nilMergeBuilder() *mergeBuilder {
	return &mergeBuilder{stmt: &mergeStmt{err: ErrNilOperand}, dialect: Postgres()}
}

func (b *mergeBuilder) clone() *mergeBuilder {
	return &mergeBuilder{
		stmt:            b.stmt.clone(),
		dialect:         b.dialect,
		dialectExplicit: b.dialectExplicit,
	}
}

func (b *mergeBuilder) render(bld *builder)         { b.stmt.render(bld) }
func (b *mergeBuilder) projectionFields() []node    { return b.stmt.projectionFields() }
func (b *mergeBuilder) boundDialect() Dialect       { return b.dialect }
func (b *mergeBuilder) SQL() (string, []any, error) { return b.SQLFor(b.dialect) }

func (b *mergeBuilder) SQLFor(d Dialect) (string, []any, error) {
	bld := newBuilder(d)
	b.stmt.render(bld)
	return bld.result()
}

func (b *mergeBuilder) sqlForQuerier(q Querier) (string, []any, error) {
	d, m := resolveDialectAndMapping(q, b.dialect, b.dialectExplicit)
	bld := newBuilderWithMapping(d, m)
	b.stmt.render(bld)
	return bld.result()
}

func (b *mergeBuilder) using(d Dialect) *mergeBuilder {
	cp := b.clone()
	if d == nil {
		cp.dialect = Postgres()
		cp.dialectExplicit = false
		return cp
	}
	cp.dialect = d
	cp.dialectExplicit = true
	return cp
}

func (b *mergeBuilder) attachReturning(cols []AnyField) (node, Dialect, bool) {
	cp := b.clone()
	cp.stmt.returning = newReturning(cols)
	return cp, cp.dialect, cp.dialectExplicit
}

func (b *mergeBuilder) execute(ctx context.Context, db Querier) (sql.Result, error) {
	if isNilInterface(db) {
		return nil, ErrNilDB
	}
	query, args, err := b.sqlForQuerier(db)
	if err != nil {
		return nil, err
	}
	res, err := db.ExecContext(ctx, query, args...)
	return res, TranslateError(err)
}

func (b *mergeBuilder) setSource(src Table) *mergeBuilder {
	cp := b.clone()
	if isNilTable(src) {
		cp.stmt.err = ErrNilTable
		return cp
	}
	cp.stmt.source = src
	return cp
}

func (b *mergeBuilder) setOn(cond Condition) *mergeBuilder {
	cp := b.clone()
	if isNilNode(cond) {
		cp.stmt.err = ErrNilOperand
		return cp
	}
	cp.stmt.on = cond
	return cp
}

func (b *mergeBuilder) addClause(cl mergeWhenClause) *mergeBuilder {
	cp := b.clone()
	cp.stmt.clauses = append(cp.stmt.clauses, cl)
	return cp
}

func buildMergeUpdateClause(kind mergeClauseKind, requireCond bool, cond Condition, assignments []Assignment) mergeWhenClause {
	if requireCond && isNilNode(cond) {
		return mergeWhenClause{kind: kind, err: ErrNilOperand}
	}
	if len(assignments) == 0 {
		return mergeWhenClause{kind: kind, err: ErrInvalidAssignment}
	}
	nodes := make([]node, len(assignments))
	for i, a := range assignments {
		if isNilNode(a) {
			return mergeWhenClause{kind: kind, err: ErrInvalidAssignment}
		}
		nodes[i] = a
	}
	return mergeWhenClause{kind: kind, cond: cond, assignments: nodes}
}

func buildMergeSimpleClause(kind mergeClauseKind, requireCond bool, cond Condition) mergeWhenClause {
	if requireCond && isNilNode(cond) {
		return mergeWhenClause{kind: kind, err: ErrNilOperand}
	}
	return mergeWhenClause{kind: kind, cond: cond}
}

func buildMergeInsertAssignments(requireCond bool, cond Condition, assignments []Assignment) mergeWhenClause {
	if requireCond && isNilNode(cond) {
		return mergeWhenClause{kind: mergeNotMatchedInsert, err: ErrNilOperand}
	}
	if len(assignments) == 0 {
		return mergeWhenClause{kind: mergeNotMatchedInsert, err: ErrInvalidAssignment}
	}
	cols := make([]string, len(assignments))
	vals := make([]node, len(assignments))
	for i, a := range assignments {
		an, ok := a.(*assignmentNode)
		if !ok || an == nil {
			return mergeWhenClause{kind: mergeNotMatchedInsert, err: ErrInvalidAssignment}
		}
		cols[i] = an.column
		vals[i] = an.val
	}
	return mergeWhenClause{kind: mergeNotMatchedInsert, cond: cond, columns: cols, values: vals}
}

func buildMergeInsertValues(requireCond bool, cond Condition, cols []AnyField, vals []any) mergeWhenClause {
	if requireCond && isNilNode(cond) {
		return mergeWhenClause{kind: mergeNotMatchedInsert, err: ErrNilOperand}
	}
	if len(cols) == 0 {
		return mergeWhenClause{kind: mergeNotMatchedInsert, err: ErrEmptyInsert}
	}
	if len(cols) != len(vals) {
		return mergeWhenClause{kind: mergeNotMatchedInsert, err: ErrColumnValueMismatch}
	}
	names, err := columnNames(cols)
	if err != nil {
		return mergeWhenClause{kind: mergeNotMatchedInsert, err: err}
	}
	nodes := make([]node, len(vals))
	for i, v := range vals {
		if n, ok := v.(node); ok {
			if isNilNode(n) {
				return mergeWhenClause{kind: mergeNotMatchedInsert, err: ErrNilOperand}
			}
			nodes[i] = n
			continue
		}
		if fb := findFieldBinder(cols[i]); fb != nil {
			nodes[i] = fb.bindValue(v)
			continue
		}
		nodes[i] = bindOf(v)
	}
	return mergeWhenClause{kind: mergeNotMatchedInsert, cond: cond, columns: names, values: nodes}
}

// MergeUsingStep awaits the USING source table or subquery.
type MergeUsingStep struct {
	b *mergeBuilder
}

// MergeOnStep awaits the ON join condition between target and source.
type MergeOnStep struct {
	b *mergeBuilder
}

// MergeWhenStep accepts one or more WHEN clauses, an optional RETURNING clause
// (PostgreSQL 17+), dialect binding, and execution.
type MergeWhenStep struct {
	b *mergeBuilder
}

func wrapMergeUsing(b *mergeBuilder) MergeUsingStep { return MergeUsingStep{b: b} }
func wrapMergeOn(b *mergeBuilder) MergeOnStep       { return MergeOnStep{b: b} }
func wrapMergeWhen(b *mergeBuilder) MergeWhenStep   { return MergeWhenStep{b: b} }

func (s MergeUsingStep) builder() *mergeBuilder {
	if s.b == nil {
		return nilMergeBuilder()
	}
	return s.b
}

func (s MergeOnStep) builder() *mergeBuilder {
	if s.b == nil {
		return nilMergeBuilder()
	}
	return s.b
}

func (s MergeWhenStep) builder() *mergeBuilder {
	if s.b == nil {
		return nilMergeBuilder()
	}
	return s.b
}

// MergeInto begins a PostgreSQL MERGE INTO statement targeting t.
func MergeInto(target Table) MergeUsingStep {
	stmt := &mergeStmt{}
	switch {
	case isNilTable(target):
		stmt.err = ErrNilTable
	case isNonWritableTable(target):
		stmt.err = ErrNonWritableTable
	default:
		stmt.target = target
	}
	return wrapMergeUsing(&mergeBuilder{stmt: stmt, dialect: Postgres()})
}

// UsingTable supplies the source table, CTE, or DerivedTable for MERGE ... USING.
func (s MergeUsingStep) UsingTable(source Table) MergeOnStep {
	return wrapMergeOn(s.builder().setSource(source))
}

// UsingQuery supplies a subquery wrapped as a derived table with alias for MERGE ... USING.
func (s MergeUsingStep) UsingQuery(sub Subquery, alias string) MergeOnStep {
	return wrapMergeOn(s.builder().setSource(AsTable(sub, alias)))
}

// On sets the join condition matching source rows against target rows.
func (s MergeOnStep) On(cond Condition) MergeWhenStep {
	return wrapMergeWhen(s.builder().setOn(cond))
}

// WhenMatchedThenUpdate adds WHEN MATCHED THEN UPDATE SET ...
func (s MergeWhenStep) WhenMatchedThenUpdate(assignments ...Assignment) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeUpdateClause(mergeMatchedUpdate, false, nil, assignments)))
}

// WhenMatchedAndThenUpdate adds WHEN MATCHED AND cond THEN UPDATE SET ...
func (s MergeWhenStep) WhenMatchedAndThenUpdate(cond Condition, assignments ...Assignment) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeUpdateClause(mergeMatchedUpdate, true, cond, assignments)))
}

// WhenMatchedThenDelete adds WHEN MATCHED THEN DELETE.
func (s MergeWhenStep) WhenMatchedThenDelete() MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeSimpleClause(mergeMatchedDelete, false, nil)))
}

// WhenMatchedAndThenDelete adds WHEN MATCHED AND cond THEN DELETE.
func (s MergeWhenStep) WhenMatchedAndThenDelete(cond Condition) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeSimpleClause(mergeMatchedDelete, true, cond)))
}

// WhenMatchedThenDoNothing adds WHEN MATCHED THEN DO NOTHING.
func (s MergeWhenStep) WhenMatchedThenDoNothing() MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeSimpleClause(mergeMatchedDoNothing, false, nil)))
}

// WhenMatchedAndThenDoNothing adds WHEN MATCHED AND cond THEN DO NOTHING.
func (s MergeWhenStep) WhenMatchedAndThenDoNothing(cond Condition) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeSimpleClause(mergeMatchedDoNothing, true, cond)))
}

// WhenNotMatchedThenInsert adds WHEN NOT MATCHED THEN INSERT (cols...) VALUES (vals...)
// derived from the given column assignments.
func (s MergeWhenStep) WhenNotMatchedThenInsert(assignments ...Assignment) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeInsertAssignments(false, nil, assignments)))
}

// WhenNotMatchedAndThenInsert adds WHEN NOT MATCHED AND cond THEN INSERT (cols...) VALUES (vals...)
// derived from the given column assignments.
func (s MergeWhenStep) WhenNotMatchedAndThenInsert(cond Condition, assignments ...Assignment) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeInsertAssignments(true, cond, assignments)))
}

// WhenNotMatchedThenInsertValues adds WHEN NOT MATCHED THEN INSERT (cols...) VALUES (vals...).
// Field/expression values render as SQL expressions; Go values bind through the column's binder.
func (s MergeWhenStep) WhenNotMatchedThenInsertValues(cols []AnyField, vals ...any) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeInsertValues(false, nil, cols, vals)))
}

// WhenNotMatchedAndThenInsertValues adds WHEN NOT MATCHED AND cond THEN INSERT (cols...) VALUES (vals...).
func (s MergeWhenStep) WhenNotMatchedAndThenInsertValues(cond Condition, cols []AnyField, vals ...any) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeInsertValues(true, cond, cols, vals)))
}

// WhenNotMatchedThenDoNothing adds WHEN NOT MATCHED THEN DO NOTHING.
func (s MergeWhenStep) WhenNotMatchedThenDoNothing() MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeSimpleClause(mergeNotMatchedDoNothing, false, nil)))
}

// WhenNotMatchedAndThenDoNothing adds WHEN NOT MATCHED AND cond THEN DO NOTHING.
func (s MergeWhenStep) WhenNotMatchedAndThenDoNothing(cond Condition) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeSimpleClause(mergeNotMatchedDoNothing, true, cond)))
}

// WhenNotMatchedBySourceThenDelete adds WHEN NOT MATCHED BY SOURCE THEN DELETE (PostgreSQL 17+).
func (s MergeWhenStep) WhenNotMatchedBySourceThenDelete() MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeSimpleClause(mergeNotMatchedBySourceDelete, false, nil)))
}

// WhenNotMatchedBySourceAndThenDelete adds WHEN NOT MATCHED BY SOURCE AND cond THEN DELETE (PostgreSQL 17+).
func (s MergeWhenStep) WhenNotMatchedBySourceAndThenDelete(cond Condition) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeSimpleClause(mergeNotMatchedBySourceDelete, true, cond)))
}

// WhenNotMatchedBySourceThenUpdate adds WHEN NOT MATCHED BY SOURCE THEN UPDATE SET ... (PostgreSQL 17+).
func (s MergeWhenStep) WhenNotMatchedBySourceThenUpdate(assignments ...Assignment) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeUpdateClause(mergeNotMatchedBySourceUpdate, false, nil, assignments)))
}

// WhenNotMatchedBySourceAndThenUpdate adds WHEN NOT MATCHED BY SOURCE AND cond THEN UPDATE SET ... (PostgreSQL 17+).
func (s MergeWhenStep) WhenNotMatchedBySourceAndThenUpdate(cond Condition, assignments ...Assignment) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeUpdateClause(mergeNotMatchedBySourceUpdate, true, cond, assignments)))
}

// WhenNotMatchedBySourceThenDoNothing adds WHEN NOT MATCHED BY SOURCE THEN DO NOTHING (PostgreSQL 17+).
func (s MergeWhenStep) WhenNotMatchedBySourceThenDoNothing() MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeSimpleClause(mergeNotMatchedBySourceDoNothing, false, nil)))
}

// WhenNotMatchedBySourceAndThenDoNothing adds WHEN NOT MATCHED BY SOURCE AND cond THEN DO NOTHING (PostgreSQL 17+).
func (s MergeWhenStep) WhenNotMatchedBySourceAndThenDoNothing(cond Condition) MergeWhenStep {
	return wrapMergeWhen(s.builder().addClause(buildMergeSimpleClause(mergeNotMatchedBySourceDoNothing, true, cond)))
}

// Returning adds a dynamic RETURNING clause (PostgreSQL 17+).
func (s MergeWhenStep) Returning(cols ...AnyField) ReturningStep[Record] {
	return makeReturningDynamic(s.builder().attachReturning, cols)
}

// Returning1 adds a typed 1-column RETURNING clause (PostgreSQL 17+).
func (s MergeWhenStep) Returning1[T1 any](f1 SelectField[T1]) ReturningStep[Record1[T1]] {
	return makeReturning1(s.builder().attachReturning, f1)
}

// Returning2 adds a typed 2-column RETURNING clause (PostgreSQL 17+).
func (s MergeWhenStep) Returning2[T1, T2 any](f1 SelectField[T1], f2 SelectField[T2]) ReturningStep[Record2[T1, T2]] {
	return makeReturning2(s.builder().attachReturning, f1, f2)
}

// Returning3 adds a typed 3-column RETURNING clause (PostgreSQL 17+).
func (s MergeWhenStep) Returning3[T1, T2, T3 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3]) ReturningStep[Record3[T1, T2, T3]] {
	return makeReturning3(s.builder().attachReturning, f1, f2, f3)
}

// Returning4 adds a typed 4-column RETURNING clause (PostgreSQL 17+).
func (s MergeWhenStep) Returning4[T1, T2, T3, T4 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4]) ReturningStep[Record4[T1, T2, T3, T4]] {
	return makeReturning4(s.builder().attachReturning, f1, f2, f3, f4)
}

// Returning5 adds a typed 5-column RETURNING clause (PostgreSQL 17+).
func (s MergeWhenStep) Returning5[T1, T2, T3, T4, T5 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5]) ReturningStep[Record5[T1, T2, T3, T4, T5]] {
	return makeReturning5(s.builder().attachReturning, f1, f2, f3, f4, f5)
}

// Returning6 adds a typed 6-column RETURNING clause (PostgreSQL 17+).
func (s MergeWhenStep) Returning6[T1, T2, T3, T4, T5, T6 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5], f6 SelectField[T6]) ReturningStep[Record6[T1, T2, T3, T4, T5, T6]] {
	return makeReturning6(s.builder().attachReturning, f1, f2, f3, f4, f5, f6)
}

func (s MergeWhenStep) render(b *builder)                       { s.builder().render(b) }
func (s MergeWhenStep) SQL() (string, []any, error)             { return s.builder().SQL() }
func (s MergeWhenStep) SQLFor(d Dialect) (string, []any, error) { return s.builder().SQLFor(d) }
func (s MergeWhenStep) boundDialect() Dialect                   { return s.builder().boundDialect() }
func (s MergeWhenStep) isDialectExplicit() bool                 { return s.builder().dialectExplicit }
func (s MergeWhenStep) sqlForQuerier(q Querier) (string, []any, error) {
	return s.builder().sqlForQuerier(q)
}

// Using selects the dialect used by SQL and Execute.
func (s MergeWhenStep) Using(d Dialect) MergeWhenStep {
	return wrapMergeWhen(s.builder().using(d))
}

// Execute runs the MERGE statement via ExecContext.
func (s MergeWhenStep) Execute(ctx context.Context, db Querier) (sql.Result, error) {
	return s.builder().execute(ctx, db)
}

// MergeAction returns the PostgreSQL 17+ merge_action() expression usable in
// MERGE ... RETURNING clauses, yielding "INSERT", "UPDATE", or "DELETE".
func MergeAction() StringField {
	return stringField{field: field[string]{
		expr: &literalNode{sql: "merge_action()"},
		name: "merge_action",
	}}
}
