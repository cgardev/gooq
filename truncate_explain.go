package gooq

import (
	"context"
	"database/sql"
	"strings"
)

// TruncateStep builds a TRUNCATE TABLE statement (rendered as DELETE FROM on
// SQLite when no PostgreSQL-only TRUNCATE options are set).
type TruncateStep struct {
	tableSchema     string
	tableName       string
	identity        string // "", "RESTART IDENTITY", or "CONTINUE IDENTITY"
	behavior        string // "", "CASCADE", or "RESTRICT"
	dialect         Dialect
	dialectExplicit bool
	err             error
}

// Truncate begins a TRUNCATE TABLE statement for t. On SQLite, Truncate without
// PostgreSQL-only options renders DELETE FROM "t".
func Truncate(t Table) TruncateStep {
	if isNilTable(t) {
		return TruncateStep{dialect: Postgres(), err: ErrNilTable}
	}
	if isNonWritableTable(t) {
		return TruncateStep{dialect: Postgres(), err: ErrNonWritableTable}
	}
	return TruncateStep{
		tableSchema: tableSchemaOf(t),
		tableName:   t.TableName(),
		dialect:     Postgres(),
	}
}

func (s TruncateStep) activeDialect() Dialect {
	if s.dialect == nil {
		return Postgres()
	}
	return s.dialect
}

// RestartIdentity appends RESTART IDENTITY (PostgreSQL only).
func (s TruncateStep) RestartIdentity() TruncateStep {
	cp := s
	cp.identity = "RESTART IDENTITY"
	return cp
}

// ContinueIdentity appends CONTINUE IDENTITY (PostgreSQL only).
func (s TruncateStep) ContinueIdentity() TruncateStep {
	cp := s
	cp.identity = "CONTINUE IDENTITY"
	return cp
}

// Cascade appends CASCADE (PostgreSQL only).
func (s TruncateStep) Cascade() TruncateStep {
	cp := s
	cp.behavior = "CASCADE"
	return cp
}

// Restrict appends RESTRICT (PostgreSQL only).
func (s TruncateStep) Restrict() TruncateStep {
	cp := s
	cp.behavior = "RESTRICT"
	return cp
}

// Using selects the dialect used by SQL and Execute.
func (s TruncateStep) Using(d Dialect) TruncateStep {
	cp := s
	if d == nil {
		cp.dialect = Postgres()
		cp.dialectExplicit = false
		return cp
	}
	cp.dialect = d
	cp.dialectExplicit = true
	return cp
}

func (s TruncateStep) boundDialect() Dialect   { return s.activeDialect() }
func (s TruncateStep) isDialectExplicit() bool { return s.dialectExplicit }

func (s TruncateStep) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	if s.tableName == "" {
		b.setError(ErrNilTable)
		return
	}
	if b.dialect.Name() != "postgres" {
		if s.identity != "" || s.behavior != "" {
			b.setError(ErrTruncateOptionUnsupported)
			return
		}
		b.writeString("DELETE FROM ")
		b.writeTableRef(s.tableSchema, s.tableName)
		return
	}
	b.writeString("TRUNCATE TABLE ")
	b.writeTableRef(s.tableSchema, s.tableName)
	if s.identity != "" {
		b.writeString(" ")
		b.writeString(s.identity)
	}
	if s.behavior != "" {
		b.writeString(" ")
		b.writeString(s.behavior)
	}
}

// SQL renders the statement using the bound dialect.
func (s TruncateStep) SQL() (string, []any, error) { return s.SQLFor(s.activeDialect()) }

// SQLFor renders the statement using an explicit dialect.
func (s TruncateStep) SQLFor(d Dialect) (string, []any, error) {
	b := newBuilder(d)
	s.render(b)
	return b.result()
}

func (s TruncateStep) sqlForQuerier(q Querier) (string, []any, error) {
	d, m := resolveDialectAndMapping(q, s.activeDialect(), s.dialectExplicit)
	b := newBuilderWithMapping(d, m)
	s.render(b)
	return b.result()
}

// Execute runs the TRUNCATE statement via ExecContext.
func (s TruncateStep) Execute(ctx context.Context, db Querier) (sql.Result, error) {
	if isNilInterface(db) {
		return nil, ErrNilDB
	}
	query, args, err := s.sqlForQuerier(db)
	if err != nil {
		return nil, err
	}
	res, err := db.ExecContext(ctx, query, args...)
	return res, TranslateError(err)
}

// ExplainFormat specifies the output format of a PostgreSQL EXPLAIN statement.
type ExplainFormat string

const (
	ExplainText ExplainFormat = "TEXT"
	ExplainJSON ExplainFormat = "JSON"
	ExplainYAML ExplainFormat = "YAML"
	ExplainXML  ExplainFormat = "XML"
)

func isValidExplainFormat(f ExplainFormat) bool {
	switch f {
	case ExplainText, ExplainJSON, ExplainYAML, ExplainXML:
		return true
	default:
		return false
	}
}

// ExplainStep wraps any Statement in EXPLAIN (PostgreSQL) or EXPLAIN QUERY PLAN
// (SQLite).
type ExplainStep struct {
	stmt            node
	analyze         bool
	buffers         bool
	costs           *bool
	format          ExplainFormat
	dialect         Dialect
	dialectExplicit bool
	err             error
}

// Explain wraps stmt in an EXPLAIN (PostgreSQL) or EXPLAIN QUERY PLAN (SQLite)
// statement.
func Explain(stmt Statement) ExplainStep {
	if isNilInterface(stmt) {
		return ExplainStep{dialect: Postgres(), err: ErrNilOperand}
	}
	n, ok := stmt.(node)
	if !ok || isNilNode(n) {
		return ExplainStep{dialect: Postgres(), err: ErrNilOperand}
	}
	d := Dialect(Postgres())
	if bp, ok := stmt.(boundDialectProvider); ok && bp.boundDialect() != nil {
		d = bp.boundDialect()
	}
	explicit := false
	if ep, ok := stmt.(dialectExplicitProvider); ok {
		explicit = ep.isDialectExplicit()
	}
	return ExplainStep{stmt: n, dialect: d, dialectExplicit: explicit}
}

// ExplainAnalyze is a shorthand for Explain(stmt).Analyze().
func ExplainAnalyze(stmt Statement) ExplainStep {
	return Explain(stmt).Analyze()
}

func (s ExplainStep) activeDialect() Dialect {
	if s.dialect == nil {
		return Postgres()
	}
	return s.dialect
}

// Analyze enables EXPLAIN (ANALYZE) (PostgreSQL only).
func (s ExplainStep) Analyze() ExplainStep {
	cp := s
	cp.analyze = true
	return cp
}

// Buffers enables EXPLAIN (BUFFERS) (PostgreSQL only).
func (s ExplainStep) Buffers() ExplainStep {
	cp := s
	cp.buffers = true
	return cp
}

// Costs sets EXPLAIN (COSTS true|false) (PostgreSQL only).
func (s ExplainStep) Costs(on bool) ExplainStep {
	cp := s
	v := on
	cp.costs = &v
	return cp
}

// Format sets EXPLAIN (FORMAT TEXT|JSON|YAML|XML) (PostgreSQL only for
// non-TEXT formats).
func (s ExplainStep) Format(f ExplainFormat) ExplainStep {
	cp := s
	cp.format = f
	return cp
}

// Using selects the dialect used by SQL and FetchPlan.
func (s ExplainStep) Using(d Dialect) ExplainStep {
	cp := s
	if d == nil {
		cp.dialect = Postgres()
		cp.dialectExplicit = false
		return cp
	}
	cp.dialect = d
	cp.dialectExplicit = true
	return cp
}

func (s ExplainStep) boundDialect() Dialect   { return s.activeDialect() }
func (s ExplainStep) isDialectExplicit() bool { return s.dialectExplicit }

func (s ExplainStep) pgOptions() ([]string, error) {
	var opts []string
	if s.analyze {
		opts = append(opts, "ANALYZE")
	}
	if s.buffers {
		opts = append(opts, "BUFFERS")
	}
	if s.costs != nil {
		if *s.costs {
			opts = append(opts, "COSTS true")
		} else {
			opts = append(opts, "COSTS false")
		}
	}
	if s.format != "" {
		if !isValidExplainFormat(s.format) {
			return nil, ErrExplainOptionUnsupported
		}
		opts = append(opts, "FORMAT "+string(s.format))
	}
	return opts, nil
}

func (s ExplainStep) hasSQLiteUnsupportedOptions() bool {
	if s.analyze || s.buffers || s.costs != nil {
		return true
	}
	return s.format != "" && s.format != ExplainText
}

func (s ExplainStep) render(b *builder) {
	if s.err != nil {
		b.setError(s.err)
		return
	}
	if isNilNode(s.stmt) {
		b.setError(ErrNilOperand)
		return
	}
	if b.dialect.Name() != "postgres" {
		if s.hasSQLiteUnsupportedOptions() {
			b.setError(ErrExplainOptionUnsupported)
			return
		}
		b.writeString("EXPLAIN QUERY PLAN ")
		s.stmt.render(b)
		return
	}
	opts, err := s.pgOptions()
	if err != nil {
		b.setError(err)
		return
	}
	b.writeString("EXPLAIN ")
	if len(opts) > 0 {
		b.writeString("(")
		b.writeString(strings.Join(opts, ", "))
		b.writeString(") ")
	}
	s.stmt.render(b)
}

// SQL renders the EXPLAIN statement using the bound dialect.
func (s ExplainStep) SQL() (string, []any, error) { return s.SQLFor(s.activeDialect()) }

// SQLFor renders the EXPLAIN statement using an explicit dialect.
func (s ExplainStep) SQLFor(d Dialect) (string, []any, error) {
	b := newBuilder(d)
	s.render(b)
	return b.result()
}

func (s ExplainStep) sqlForQuerier(q Querier) (string, []any, error) {
	d, m := resolveDialectAndMapping(q, s.activeDialect(), s.dialectExplicit)
	b := newBuilderWithMapping(d, m)
	s.render(b)
	return b.result()
}

func explainDetailColumnIndex(cols []string) int {
	for i, c := range cols {
		if strings.EqualFold(c, "detail") {
			return i
		}
	}
	return len(cols) - 1
}

// FetchPlan executes the EXPLAIN statement and returns the plan lines. On
// PostgreSQL each row has one text column; on SQLite EXPLAIN QUERY PLAN returns
// four columns and FetchPlan extracts the "detail" column from each row.
func (s ExplainStep) FetchPlan(ctx context.Context, db Querier) ([]string, error) {
	if isNilInterface(db) {
		return nil, ErrNilDB
	}
	query, args, err := s.sqlForQuerier(db)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, TranslateError(err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, TranslateError(err)
	}
	if len(cols) == 0 {
		return nil, nil
	}
	detailIdx := explainDetailColumnIndex(cols)
	dests := make([]any, len(cols))
	vals := make([]sql.NullString, len(cols))
	for i := range dests {
		dests[i] = &vals[i]
	}

	var lines []string
	for rows.Next() {
		if err := rows.Scan(dests...); err != nil {
			return nil, TranslateError(err)
		}
		lines = append(lines, vals[detailIdx].String)
	}
	if err := rows.Err(); err != nil {
		return nil, TranslateError(err)
	}
	if err := rows.Close(); err != nil {
		return nil, TranslateError(err)
	}
	return lines, nil
}
