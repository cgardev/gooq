package gooq

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// builder accumulates the rendered SQL text together with its ordered bind
// arguments while a statement tree renders itself node by node. A single
// builder owns both the SQL buffer and the argument slice so that placeholder
// numbering always matches argument order, regardless of dialect.
type builder struct {
	dialect Dialect
	mapping RenderMapping
	sql     strings.Builder
	args    []any
	err     error

	// declareAlias is true while the projection list of a SELECT or RETURNING is
	// rendered, signalling aliased expressions to emit their "AS alias" clause.
	declareAlias bool

	// unqualifiedCols is true while rendering compound-query ORDER BY terms,
	// where PostgreSQL requires unqualified output column names.
	unqualifiedCols bool

	// inlineAll is true during SQLInlined rendering so every bind parameter is
	// formatted as a safe SQL literal directly into the SQL text.
	inlineAll bool
}

// newBuilder creates a builder bound to the given dialect, defaulting to
// PostgreSQL when d is nil.
func newBuilder(d Dialect) *builder {
	return newBuilderWithMapping(d, RenderMapping{})
}

func newBuilderWithMapping(d Dialect, m RenderMapping) *builder {
	if d == nil {
		d = Postgres()
	}
	return &builder{dialect: d, mapping: m}
}

func (b *builder) mapTableRef(schema, table string) (string, string) {
	if mapped, ok := b.mapping.Schemas[schema]; ok {
		schema = mapped
	}
	if mapped, ok := b.mapping.Tables[table]; ok && mapped != "" {
		table = mapped
	}
	return schema, table
}

func (b *builder) writeTableRef(schema, table string) {
	schema, table = b.mapTableRef(schema, table)
	if schema != "" {
		b.writeIdentifier(schema, table)
		return
	}
	b.writeIdentifier(table)
}

func (b *builder) mapQualifier(qualifier string) string {
	if mapped, ok := b.mapping.Tables[qualifier]; ok && mapped != "" {
		return mapped
	}
	return qualifier
}

// writeString appends raw SQL text to the buffer.
func (b *builder) writeString(s string) {
	b.sql.WriteString(s)
}

// writeIdentifier appends one or more identifier parts, each quoted and escaped
// by the active dialect and joined with a period.
func (b *builder) writeIdentifier(parts ...string) {
	for i, p := range parts {
		if i > 0 {
			b.sql.WriteByte('.')
		}
		b.sql.WriteString(b.dialect.quoteIdentifier(p))
	}
}

// bind appends a bind argument and writes its dialect-specific placeholder, or
// formats the literal inline when inlineAll is active.
func (b *builder) bind(v any) {
	if nr, ok := v.(sql.Null[json.RawMessage]); ok {
		if !nr.Valid {
			v = nil
		} else {
			v = []byte(nr.V)
		}
	}
	if b.inlineAll {
		b.writeInlineLiteral(v)
		return
	}
	b.args = append(b.args, v)
	b.sql.WriteString(b.dialect.placeholder(len(b.args)))
}

// setError records the first deferred error encountered while rendering. A
// rendering error (for example, an unsupported clause for the active dialect)
// is surfaced by SQL, SQLFor, Fetch, and Execute rather than panicking.
func (b *builder) setError(err error) {
	if b.err == nil {
		b.err = err
	}
}

// result returns the rendered SQL, the ordered argument slice, and any deferred
// rendering error.
func (b *builder) result() (string, []any, error) {
	if b.err != nil {
		return "", nil, b.err
	}
	return b.sql.String(), b.args, nil
}
