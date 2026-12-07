package gooq

import (
	"database/sql"
	"strings"
)

// isNonWritableTable reports whether t is a CTE or DerivedTable, which cannot
// be used as the physical target of INSERT, UPDATE, DELETE, MERGE, or TRUNCATE.
func isNonWritableTable(t Table) bool {
	switch t.(type) {
	case CTE, *CTE, CTENameStep, *CTENameStep, DerivedTable, *DerivedTable:
		return true
	default:
		return false
	}
}

// scannedNode attaches a fieldScanner and/or fieldBinder to a re-qualified
// column node (for example from a CTE or DerivedTable) so ConvertedField and
// ArrayField bind and scan behavior survives projection through CTEs and
// derived tables.
type scannedNode struct {
	inner   node
	scanner fieldScanner
	binder  fieldBinder
}

func (n *scannedNode) render(b *builder) { n.inner.render(b) }
func (n *scannedNode) wrapScanDest(dst any) sql.Scanner {
	if n.scanner == nil {
		return nil
	}
	return n.scanner.wrapScanDest(dst)
}
func (n *scannedNode) bindValue(v any) node {
	if n.binder == nil {
		return bindOf(v)
	}
	return n.binder.bindValue(v)
}

func qualifiedSubqueryColNode(qualifier, colName string, orig node) node {
	col := &columnNode{qualifier: qualifier, name: colName, aliased: true}
	fs := findFieldScanner(orig)
	fb := findFieldBinder(orig)
	if fs != nil || fb != nil {
		return &scannedNode{inner: col, scanner: fs, binder: fb}
	}
	return col
}

// CTE represents a Common Table Expression ("name [(cols)] AS [MATERIALIZED |
// NOT MATERIALIZED] (SELECT ...)") that satisfies Table for use in FROM, JOIN,
// UPDATE ... FROM, and DELETE ... USING.
type CTE struct {
	name         string
	alias        string
	columns      []string
	query        Subquery
	materialized string
	err          error
}

// CTENameStep builds a CTE with an optional column list before attaching its
// defining query via As, AsMaterialized, or AsNotMaterialized.
type CTENameStep struct {
	name    string
	columns []string
	err     error
}

// NameCTE begins a CTE definition with the given name.
func NameCTE(name string) CTENameStep {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return CTENameStep{err: ErrInvalidAlias}
	}
	return CTENameStep{name: trimmed}
}

// Columns declares explicit output column names for the CTE ("name (c1, c2) AS ...").
func (s CTENameStep) Columns(cols ...string) CTENameStep {
	cp := CTENameStep{name: s.name, columns: append([]string(nil), s.columns...), err: s.err}
	for _, c := range cols {
		c = strings.TrimSpace(c)
		if c == "" {
			if cp.err == nil {
				cp.err = ErrInvalidAlias
			}
			return cp
		}
		cp.columns = append(cp.columns, c)
	}
	return cp
}

func (s CTENameStep) build(query Subquery, materialized string) CTE {
	err := s.err
	if err == nil && isNilNode(query) {
		err = ErrNilOperand
	}
	return CTE{
		name:         s.name,
		columns:      append([]string(nil), s.columns...),
		query:        query,
		materialized: materialized,
		err:          err,
	}
}

// As completes the CTE definition with the given subquery.
func (s CTENameStep) As(query Subquery) CTE { return s.build(query, "") }

// AsMaterialized completes the CTE definition with AS MATERIALIZED (...).
func (s CTENameStep) AsMaterialized(query Subquery) CTE { return s.build(query, "MATERIALIZED") }

// AsNotMaterialized completes the CTE definition with AS NOT MATERIALIZED (...).
func (s CTENameStep) AsNotMaterialized(query Subquery) CTE {
	return s.build(query, "NOT MATERIALIZED")
}

// TableName returns the CTE's declared name so a CTENameStep can serve as a
// self-reference inside a WITH RECURSIVE query before As(...) is called.
func (s CTENameStep) TableName() string { return s.name }

func (s CTENameStep) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	if s.name == "" {
		b.setError(ErrInvalidAlias)
		return
	}
	b.writeIdentifier(s.name)
}

// Field returns a typed Field[T] referencing col's output name on this CTE
// (useful inside recursive CTE definitions before As(...) is called).
func (s CTENameStep) Field[T any](col Field[T]) Field[T] {
	return qualifiedTableField[T](s.name, s.err, col)
}

// NullField returns a typed NullField[T] referencing col's output name on this CTE.
func (s CTENameStep) NullField[T any](col NullField[T]) NullField[T] {
	return qualifiedTableNullField[T](s.name, s.err, col)
}

// Column returns a typed Field[T] referencing an explicit column name on this CTE.
func (s CTENameStep) Column[T any](name string) Field[T] {
	return qualifiedTableColumn[T](s.name, s.err, name)
}

// NullColumn returns a typed NullField[T] referencing an explicit column name on this CTE.
func (s CTENameStep) NullColumn[T any](name string) NullField[T] {
	return qualifiedTableNullColumn[T](s.name, s.err, name)
}

func qualifiedTableField[T any](qualifier string, tableErr error, col Field[T]) Field[T] {
	if tableErr != nil {
		return field[T]{expr: &errNode{err: tableErr}}
	}
	if isNilNode(col) || col.Name() == "" {
		return field[T]{expr: &errNode{err: ErrNilOperand}}
	}
	return field[T]{
		expr: qualifiedSubqueryColNode(qualifier, col.Name(), col),
		name: col.Name(),
	}
}

func qualifiedTableNullField[T any](qualifier string, tableErr error, col NullField[T]) NullField[T] {
	if tableErr != nil {
		return nullField[T]{expr: &errNode{err: tableErr}}
	}
	if isNilNode(col) || col.Name() == "" {
		return nullField[T]{expr: &errNode{err: ErrNilOperand}}
	}
	return nullField[T]{
		expr: qualifiedSubqueryColNode(qualifier, col.Name(), col),
		name: col.Name(),
	}
}

func qualifiedTableColumn[T any](qualifier string, tableErr error, name string) Field[T] {
	if tableErr != nil {
		return field[T]{expr: &errNode{err: tableErr}}
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return field[T]{expr: &errNode{err: ErrInvalidAlias}}
	}
	return field[T]{
		expr: &columnNode{qualifier: qualifier, name: trimmed, aliased: true},
		name: trimmed,
	}
}

func qualifiedTableNullColumn[T any](qualifier string, tableErr error, name string) NullField[T] {
	if tableErr != nil {
		return nullField[T]{expr: &errNode{err: tableErr}}
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nullField[T]{expr: &errNode{err: ErrInvalidAlias}}
	}
	return nullField[T]{
		expr: &columnNode{qualifier: qualifier, name: trimmed, aliased: true},
		name: trimmed,
	}
}

// AsCTE is a shorthand for NameCTE(name).As(query).
func AsCTE(name string, query Subquery) CTE {
	return NameCTE(name).As(query)
}

// TableName returns the CTE's declared name.
func (c CTE) TableName() string { return c.name }

// Qualifier returns the identifier qualifying columns of this CTE (its alias
// when aliased, otherwise its declared name).
func (c CTE) Qualifier() string {
	if c.alias != "" {
		return c.alias
	}
	return c.name
}

// As returns a copy of c referenced under an alias (useful for self-joining a CTE).
func (c CTE) As(alias string) CTE {
	cp := c
	trimmed := strings.TrimSpace(alias)
	if trimmed == "" {
		cp.err = ErrInvalidAlias
		return cp
	}
	cp.alias = trimmed
	return cp
}

// Materialized returns a copy of c marked AS MATERIALIZED.
func (c CTE) Materialized() CTE {
	cp := c
	cp.materialized = "MATERIALIZED"
	return cp
}

// NotMaterialized returns a copy of c marked AS NOT MATERIALIZED.
func (c CTE) NotMaterialized() CTE {
	cp := c
	cp.materialized = "NOT MATERIALIZED"
	return cp
}

// Field returns a typed Field[T] referencing col's output name on this CTE.
func (c CTE) Field[T any](col Field[T]) Field[T] {
	return qualifiedTableField[T](c.Qualifier(), c.err, col)
}

// NullField returns a typed NullField[T] referencing col's output name on this CTE.
func (c CTE) NullField[T any](col NullField[T]) NullField[T] {
	return qualifiedTableNullField[T](c.Qualifier(), c.err, col)
}

// Column returns a typed Field[T] referencing an explicit column name on this CTE.
func (c CTE) Column[T any](name string) Field[T] {
	return qualifiedTableColumn[T](c.Qualifier(), c.err, name)
}

// NullColumn returns a typed NullField[T] referencing an explicit column name on this CTE.
func (c CTE) NullColumn[T any](name string) NullField[T] {
	return qualifiedTableNullColumn[T](c.Qualifier(), c.err, name)
}

func (c CTE) render(b *builder) {
	if c.err != nil {
		b.setError(c.err)
		return
	}
	if c.name == "" {
		b.setError(ErrInvalidAlias)
		return
	}
	b.writeIdentifier(c.name)
	if c.alias != "" {
		b.writeString(" ")
		b.writeIdentifier(c.alias)
	}
}

func (c CTE) renderDef(b *builder) {
	if c.err != nil {
		b.setError(c.err)
		return
	}
	if c.name == "" {
		b.setError(ErrInvalidAlias)
		return
	}
	if isNilNode(c.query) {
		b.setError(ErrNilOperand)
		return
	}
	b.writeIdentifier(c.name)
	if len(c.columns) > 0 {
		b.writeString(" (")
		for i, col := range c.columns {
			if i > 0 {
				b.writeString(", ")
			}
			b.writeIdentifier(col)
		}
		b.writeString(")")
	}
	b.writeString(" AS ")
	if c.materialized != "" {
		b.writeString(c.materialized)
		b.writeString(" ")
	}
	c.query.renderSubquery(b)
}

type withClause struct {
	recursive bool
	ctes      []CTE
	err       error
}

func (w *withClause) clone() *withClause {
	if w == nil {
		return nil
	}
	cp := *w
	cp.ctes = append([]CTE(nil), w.ctes...)
	return &cp
}

func (w *withClause) prepend(prefix *withClause) *withClause {
	if prefix == nil {
		return w.clone()
	}
	if w == nil {
		return prefix.clone()
	}
	merged := &withClause{
		recursive: prefix.recursive || w.recursive,
		ctes:      make([]CTE, 0, len(prefix.ctes)+len(w.ctes)),
		err:       prefix.err,
	}
	if merged.err == nil {
		merged.err = w.err
	}
	merged.ctes = append(merged.ctes, prefix.ctes...)
	merged.ctes = append(merged.ctes, w.ctes...)
	return merged
}

func (w *withClause) render(b *builder) {
	if w.err != nil {
		b.setError(w.err)
		return
	}
	if len(w.ctes) == 0 {
		b.setError(ErrEmptyWith)
		return
	}
	b.writeString("WITH ")
	if w.recursive {
		b.writeString("RECURSIVE ")
	}
	for i, c := range w.ctes {
		if i > 0 {
			b.writeString(", ")
		}
		c.renderDef(b)
	}
	b.writeString(" ")
}

// WithStep accumulates one or more CTEs and starts a SELECT, INSERT, UPDATE, or
// DELETE statement carrying that WITH clause.
type WithStep struct {
	with *withClause
}

func newWithStep(recursive bool, ctes []CTE) WithStep {
	if len(ctes) == 0 {
		return WithStep{with: &withClause{recursive: recursive, err: ErrEmptyWith}}
	}
	return WithStep{with: &withClause{
		recursive: recursive,
		ctes:      append([]CTE(nil), ctes...),
	}}
}

// With begins a WITH clause declaring one or more CTEs.
func With(ctes ...CTE) WithStep {
	return newWithStep(false, ctes)
}

// WithRecursive begins a WITH RECURSIVE clause declaring one or more CTEs.
func WithRecursive(ctes ...CTE) WithStep {
	return newWithStep(true, ctes)
}

// With appends additional CTEs to this WITH clause using copy-on-write cloning.
func (w WithStep) With(ctes ...CTE) WithStep {
	cp := w.with.clone()
	if cp == nil {
		return With(ctes...)
	}
	if len(ctes) == 0 {
		if cp.err == nil {
			cp.err = ErrEmptyWith
		}
		return WithStep{with: cp}
	}
	cp.ctes = append(cp.ctes, ctes...)
	return WithStep{with: cp}
}

// WithRecursive appends additional CTEs and marks the WITH clause as RECURSIVE.
func (w WithStep) WithRecursive(ctes ...CTE) WithStep {
	next := w.With(ctes...)
	if next.with != nil {
		next.with.recursive = true
	}
	return next
}

func attachWithToSelect[R any](w *withClause, s SelectFromStep[R]) SelectFromStep[R] {
	cp := s.builder().clone()
	cp.stmt.with = cp.stmt.with.prepend(w)
	return wrapFrom(cp)
}

// Query attaches this WITH clause to any built SelectQuery[R] (including
// Select1..22, dynamic Select, and compound set operations).
func (w WithStep) Query[R any](q SelectQuery[R]) SelectFinalStep[R] {
	if isNilNode(q) || q.selectCore() == nil {
		return wrapFinal(nilSelectBuilder[R]())
	}
	cp := q.selectCore().clone()
	if cp.setOp != nil {
		cp.setOp.with = cp.setOp.with.prepend(w.with)
	} else {
		cp.stmt.with = cp.stmt.with.prepend(w.with)
	}
	return wrapFinal(cp)
}

func (w WithStep) Select(fields ...AnyField) SelectFromStep[Record] {
	return attachWithToSelect(w.with, Select(fields...))
}

func (w WithStep) Select1[T1 any](f1 SelectField[T1]) SelectFromStep[Record1[T1]] {
	return attachWithToSelect(w.with, Select1(f1))
}

func (w WithStep) Select2[T1, T2 any](f1 SelectField[T1], f2 SelectField[T2]) SelectFromStep[Record2[T1, T2]] {
	return attachWithToSelect(w.with, Select2(f1, f2))
}

func (w WithStep) Select3[T1, T2, T3 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3]) SelectFromStep[Record3[T1, T2, T3]] {
	return attachWithToSelect(w.with, Select3(f1, f2, f3))
}

func (w WithStep) Select4[T1, T2, T3, T4 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4]) SelectFromStep[Record4[T1, T2, T3, T4]] {
	return attachWithToSelect(w.with, Select4(f1, f2, f3, f4))
}

func (w WithStep) Select5[T1, T2, T3, T4, T5 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5]) SelectFromStep[Record5[T1, T2, T3, T4, T5]] {
	return attachWithToSelect(w.with, Select5(f1, f2, f3, f4, f5))
}

func (w WithStep) Select6[T1, T2, T3, T4, T5, T6 any](f1 SelectField[T1], f2 SelectField[T2], f3 SelectField[T3], f4 SelectField[T4], f5 SelectField[T5], f6 SelectField[T6]) SelectFromStep[Record6[T1, T2, T3, T4, T5, T6]] {
	return attachWithToSelect(w.with, Select6(f1, f2, f3, f4, f5, f6))
}

func (w WithStep) InsertInto(t Table) InsertSetStep {
	s := InsertInto(t)
	cp := s.builder().clone()
	cp.stmt.with = cp.stmt.with.prepend(w.with)
	return wrapInsertSet(cp)
}

func (w WithStep) Update(t Table) UpdateSetStep {
	s := Update(t)
	cp := s.b.clone()
	cp.stmt.with = cp.stmt.with.prepend(w.with)
	return wrapUpdateSet(cp)
}

func (w WithStep) DeleteFrom(t Table) DeleteWhereStep {
	s := DeleteFrom(t)
	cp := s.builder().clone()
	cp.stmt.with = cp.stmt.with.prepend(w.with)
	return wrapDeleteWhere(cp)
}

func (w WithStep) MergeInto(t Table) MergeUsingStep {
	s := MergeInto(t)
	cp := s.builder().clone()
	cp.stmt.with = cp.stmt.with.prepend(w.with)
	return wrapMergeUsing(cp)
}

// DerivedTable wraps a SELECT subquery as a named inline table
// "(SELECT ...) AS alias" usable in FROM and JOIN clauses.
type DerivedTable struct {
	sub   Subquery
	alias string
	err   error
}

// AsTable wraps sub as a DerivedTable with the given alias.
func AsTable(sub Subquery, alias string) DerivedTable {
	trimmed := strings.TrimSpace(alias)
	if trimmed == "" {
		return DerivedTable{err: ErrInvalidAlias}
	}
	if isNilNode(sub) {
		return DerivedTable{alias: trimmed, err: ErrNilOperand}
	}
	return DerivedTable{sub: sub, alias: trimmed}
}

// AsTable wraps this SELECT query as a DerivedTable "(SELECT ...) AS alias".
func (s SelectFinalStep[R]) AsTable(alias string) DerivedTable {
	if s.b == nil {
		return DerivedTable{err: ErrNilOperand}
	}
	return AsTable(s, alias)
}

// TableName returns the derived table's alias.
func (d DerivedTable) TableName() string { return d.alias }

func (d DerivedTable) render(b *builder) {
	if d.err != nil {
		b.setError(d.err)
		return
	}
	if d.alias == "" {
		b.setError(ErrInvalidAlias)
		return
	}
	if isNilNode(d.sub) {
		b.setError(ErrNilOperand)
		return
	}
	d.sub.renderSubquery(b)
	b.writeString(" AS ")
	b.writeIdentifier(d.alias)
}

// Field returns a typed Field[T] referencing col's output name on this derived table.
func (d DerivedTable) Field[T any](col Field[T]) Field[T] {
	return qualifiedTableField[T](d.alias, d.err, col)
}

// NullField returns a typed NullField[T] referencing col's output name on this derived table.
func (d DerivedTable) NullField[T any](col NullField[T]) NullField[T] {
	return qualifiedTableNullField[T](d.alias, d.err, col)
}

// Column returns a typed Field[T] referencing an explicit column name on this derived table.
func (d DerivedTable) Column[T any](name string) Field[T] {
	return qualifiedTableColumn[T](d.alias, d.err, name)
}

// NullColumn returns a typed NullField[T] referencing an explicit column name on this derived table.
func (d DerivedTable) NullColumn[T any](name string) NullField[T] {
	return qualifiedTableNullColumn[T](d.alias, d.err, name)
}
