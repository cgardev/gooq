package gooq

import (
	"strconv"
	"strings"
)

// Dialect supplies every database-specific SQL fragment that the otherwise
// dialect-agnostic abstract syntax tree requires while rendering itself. A
// single tree is rendered against a chosen Dialect at SQL time, which is how
// one query can target multiple databases.
//
// The interface is sealed: its operative methods are unexported, so callers
// obtain dialects only through Postgres and SQLite.
type Dialect interface {
	// Name returns the canonical dialect identifier.
	Name() string

	// quoteIdentifier quotes and escapes one identifier part (schema, table,
	// column, or alias). Qualification is handled by the caller, which joins
	// quoted parts with a period.
	quoteIdentifier(part string) string

	// placeholder returns the bind placeholder for the n-th argument, where n
	// is the one-based position of the argument in the final argument slice.
	placeholder(n int) string

	// renderLimit writes the dialect-specific LIMIT and OFFSET fragment. Either
	// bound may be nil; implementations handle the offset-without-limit case.
	renderLimit(b *builder, limit, offset *int64)

	// renderLock writes the dialect-specific row-locking fragment, rendered after
	// LIMIT and OFFSET. mode is the locking strength ("FOR UPDATE" or
	// "FOR SHARE") or the empty string when no lock was requested; skipLocked
	// requests SKIP LOCKED. SQLite has no locking clause and omits this fragment.
	renderLock(b *builder, mode string, skipLocked bool)

	// boolLiteral renders a boolean constant.
	boolLiteral(v bool) string

	// supportsReturning reports whether a RETURNING clause can be rendered.
	supportsReturning() bool

	// supportsDeleteUsing reports whether a DELETE ... USING clause can be
	// rendered. PostgreSQL supports it; SQLite does not.
	supportsDeleteUsing() bool

	// requiresConflictTarget reports whether ON CONFLICT DO UPDATE requires
	// explicit conflict target columns (PostgreSQL yes, SQLite no).
	requiresConflictTarget() bool

	// supportsSetOpAll reports whether INTERSECT ALL and EXCEPT ALL are
	// supported (PostgreSQL yes, SQLite no).
	supportsSetOpAll() bool

	// supportsConflictConstraint reports whether ON CONFLICT ON CONSTRAINT is
	// supported (PostgreSQL yes, SQLite no).
	supportsConflictConstraint() bool

	// supportsDefaultExpr reports whether DEFAULT may appear as an assignment or
	// VALUES expression (PostgreSQL yes, SQLite no).
	supportsDefaultExpr() bool

	// maxBindParams returns the maximum number of bind parameters allowed in a
	// single statement for this dialect (PostgreSQL 65535, SQLite 32766).
	maxBindParams() int

	// renderSetOpArm renders one branch of a set operation, wrapping it when
	// wrap is true so branch-level ORDER BY / LIMIT / OFFSET stay valid SQL.
	renderSetOpArm(b *builder, arm node, wrap bool)

	// renderUpsert writes the conflict-resolution tail of an INSERT statement,
	// covering everything from ON CONFLICT onward.
	renderUpsert(b *builder, u *upsertClause)

	// excludedRef renders a reference to the conflicting row's column inside an
	// upsert update assignment.
	excludedRef(b *builder, column string)
}

// Postgres returns the PostgreSQL dialect: double-quoted identifiers, numbered
// placeholders ($1, $2, ...), native RETURNING, and ON CONFLICT upserts.
func Postgres() Dialect { return postgres{} }

// SQLite returns the SQLite dialect: double-quoted identifiers, anonymous
// placeholders (?), native RETURNING, and ON CONFLICT upserts.
func SQLite() Dialect { return sqlite{} }

// quoteWith quotes an identifier part using the given quote character, doubling
// any embedded occurrence of that character to escape it.
func quoteWith(part string, q byte) string {
	c := string(q)
	return c + strings.ReplaceAll(part, c, c+c) + c
}

// renderLimitOffset writes the LIMIT/OFFSET fragment shared by every dialect
// that uses the "LIMIT n OFFSET m" form. forceLimit supplies a synthetic upper
// bound for the offset-without-limit case; an empty value omits the synthetic
// LIMIT entirely.
func renderLimitOffset(b *builder, limit, offset *int64, forceLimit string) {
	switch {
	case limit != nil:
		b.writeString(" LIMIT ")
		b.writeString(strconv.FormatInt(*limit, 10))
	case offset != nil && forceLimit != "":
		b.writeString(" LIMIT ")
		b.writeString(forceLimit)
	}
	if offset != nil {
		b.writeString(" OFFSET ")
		b.writeString(strconv.FormatInt(*offset, 10))
	}
}

type postgres struct{}

func (postgres) Name() string                     { return "postgres" }
func (postgres) quoteIdentifier(p string) string  { return quoteWith(p, '"') }
func (postgres) placeholder(n int) string         { return "$" + strconv.Itoa(n) }
func (postgres) supportsReturning() bool          { return true }
func (postgres) supportsDeleteUsing() bool        { return true }
func (postgres) requiresConflictTarget() bool     { return true }
func (postgres) supportsSetOpAll() bool           { return true }
func (postgres) supportsConflictConstraint() bool { return true }
func (postgres) supportsDefaultExpr() bool        { return true }
func (postgres) maxBindParams() int               { return 65535 }

func (postgres) renderSetOpArm(b *builder, arm node, wrap bool) {
	if !wrap {
		arm.render(b)
		return
	}
	b.writeString("(")
	arm.render(b)
	b.writeString(")")
}

func (postgres) boolLiteral(v bool) string {
	if v {
		return "TRUE"
	}
	return "FALSE"
}

func (postgres) renderLimit(b *builder, limit, offset *int64) {
	renderLimitOffset(b, limit, offset, "")
}

// renderLock writes the PostgreSQL row-locking clause after LIMIT and OFFSET.
func (postgres) renderLock(b *builder, mode string, skipLocked bool) {
	if mode == "" {
		return
	}
	b.writeString(" ")
	b.writeString(mode)
	if skipLocked {
		b.writeString(" SKIP LOCKED")
	}
}

func (postgres) excludedRef(b *builder, column string) {
	b.writeString("EXCLUDED.")
	b.writeIdentifier(column)
}

func (d postgres) renderUpsert(b *builder, u *upsertClause) {
	renderOnConflict(b, d, u)
}

type sqlite struct{}

func (sqlite) Name() string                     { return "sqlite" }
func (sqlite) quoteIdentifier(p string) string  { return quoteWith(p, '"') }
func (sqlite) placeholder(int) string           { return "?" }
func (sqlite) supportsReturning() bool          { return true }
func (sqlite) supportsDeleteUsing() bool        { return false }
func (sqlite) requiresConflictTarget() bool     { return false }
func (sqlite) supportsSetOpAll() bool           { return false }
func (sqlite) supportsConflictConstraint() bool { return false }
func (sqlite) supportsDefaultExpr() bool        { return false }
func (sqlite) maxBindParams() int               { return 32766 }

func (sqlite) renderSetOpArm(b *builder, arm node, wrap bool) {
	if !wrap {
		arm.render(b)
		return
	}
	b.writeString("SELECT * FROM (")
	arm.render(b)
	b.writeString(")")
}
func (sqlite) boolLiteral(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func (sqlite) renderLimit(b *builder, limit, offset *int64) {
	// SQLite requires a LIMIT before OFFSET; -1 means "no limit".
	renderLimitOffset(b, limit, offset, "-1")
}

// renderLock writes nothing: SQLite has no row-locking clause, so FOR UPDATE and
// FOR SHARE are silently omitted for this dialect.
func (sqlite) renderLock(b *builder, mode string, skipLocked bool) {}

func (sqlite) excludedRef(b *builder, column string) {
	b.writeString("excluded.")
	b.writeIdentifier(column)
}

func (d sqlite) renderUpsert(b *builder, u *upsertClause) {
	renderOnConflict(b, d, u)
}

func renderOnConflict(b *builder, d Dialect, u *upsertClause) {
	if u.err != nil {
		b.setError(u.err)
		return
	}
	if !renderConflictTarget(b, d, u) {
		return
	}
	if u.doNothing {
		b.writeString(" DO NOTHING")
		return
	}
	renderConflictUpdate(b, d, u)
}

func renderConflictTarget(b *builder, d Dialect, u *upsertClause) bool {
	if u.constraintName != "" {
		if !d.supportsConflictConstraint() {
			b.setError(ErrConflictConstraintUnsupported)
			return false
		}
		b.writeString(" ON CONFLICT ON CONSTRAINT ")
		b.writeIdentifier(u.constraintName)
		return true
	}
	b.writeString(" ON CONFLICT")
	if len(u.conflictCols) > 0 {
		b.writeString(" (")
		for i, c := range u.conflictCols {
			if i > 0 {
				b.writeString(", ")
			}
			b.writeIdentifier(c)
		}
		b.writeString(")")
	}
	if u.targetWhere != nil {
		if len(u.conflictCols) == 0 {
			b.setError(ErrMissingConflictTarget)
			return false
		}
		b.writeString(" WHERE ")
		u.targetWhere.render(b)
	}
	return true
}

func renderConflictUpdate(b *builder, d Dialect, u *upsertClause) {
	if len(u.conflictCols) == 0 && u.constraintName == "" && d.requiresConflictTarget() {
		b.setError(ErrMissingConflictTarget)
		return
	}
	if len(u.assignments) == 0 {
		b.setError(ErrInvalidAssignment)
		return
	}
	b.writeString(" DO UPDATE SET ")
	for i, a := range u.assignments {
		if isNilNode(a) {
			b.setError(ErrInvalidAssignment)
			return
		}
		if i > 0 {
			b.writeString(", ")
		}
		a.render(b)
	}
	if u.updateWhere != nil {
		b.writeString(" WHERE ")
		u.updateWhere.render(b)
	}
}
