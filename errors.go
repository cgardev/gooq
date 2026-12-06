package gooq

import "errors"

// ErrTooManyRows is returned by FetchOne and FetchSingle when a query yields
// more rows than the caller expected.
var ErrTooManyRows = errors.New("gooq: query returned more than one row")

// ErrReturningUnsupported is recorded when a RETURNING clause is requested for a
// dialect that does not support it. Both supported dialects (PostgreSQL and
// SQLite) render RETURNING natively, so this sentinel exists as a defensive
// guard for any dialect whose supportsReturning reports false.
var ErrReturningUnsupported = errors.New("gooq: RETURNING is not supported by this dialect")

// ErrEmptyInsert is recorded when an INSERT statement has neither columns nor a
// DEFAULT VALUES marker.
var ErrEmptyInsert = errors.New("gooq: INSERT has no columns or values")

// ErrColumnValueMismatch is recorded when an inserted row has a different number
// of values than there are columns.
var ErrColumnValueMismatch = errors.New("gooq: column count does not match value count")

// ErrNilTable is recorded when a statement clause requiring a table receives a
// nil or typed-nil Table.
var ErrNilTable = errors.New("gooq: table must not be nil")

// ErrNilOperand is recorded when a required query operand (such as a projection
// field, subquery, or set-operation branch) is nil.
var ErrNilOperand = errors.New("gooq: operand must not be nil")

// ErrInvalidAssignment is recorded when an assignment list is empty or contains
// a nil assignment.
var ErrInvalidAssignment = errors.New("gooq: assignment must not be nil or empty")

// ErrMissingConflictTarget is recorded when ON CONFLICT DO UPDATE is rendered
// without conflict target columns on a dialect that requires them (PostgreSQL).
var ErrMissingConflictTarget = errors.New("gooq: ON CONFLICT DO UPDATE requires conflict target columns")

// ErrRawArgMismatch is recorded when a RawValue fragment contains a different
// number of '?' bind markers than supplied arguments.
var ErrRawArgMismatch = errors.New("gooq: raw SQL placeholder count does not match argument count")

// ErrUnhashableKey is returned by FetchMap and FetchGroups when a key value is
// NaN or otherwise not comparable as a Go map key.
var ErrUnhashableKey = errors.New("gooq: map key value is unhashable or non-reflexive")

// ErrNullKey is returned by FetchMap and FetchGroups when a SQL NULL key cannot
// be represented distinctly by the requested non-nullable key type K.
var ErrNullKey = errors.New("gooq: SQL NULL key cannot be represented distinctly by non-nullable key type")

// ErrAmbiguousKeyColumn is returned by FetchMap and FetchGroups when the result
// set contains multiple columns matching the requested key column name.
var ErrAmbiguousKeyColumn = errors.New("gooq: ambiguous key column name appears multiple times in result set")

// ErrSetOpUnsupported is recorded when INTERSECT ALL or EXCEPT ALL is rendered
// for a dialect that does not support it (SQLite).
var ErrSetOpUnsupported = errors.New("gooq: INTERSECT ALL and EXCEPT ALL are not supported by this dialect")

// ErrConflictConstraintUnsupported is recorded when ON CONFLICT ON CONSTRAINT is
// rendered for a dialect that does not support it (SQLite).
var ErrConflictConstraintUnsupported = errors.New("gooq: ON CONFLICT ON CONSTRAINT is not supported by this dialect")

// ErrDefaultExprUnsupported is recorded when SetDefault is rendered for a
// dialect that does not support DEFAULT as an expression (SQLite).
var ErrDefaultExprUnsupported = errors.New("gooq: DEFAULT column expression is not supported by this dialect")

// ErrConflictingInsertSource is recorded when both VALUES rows and a SELECT
// source are attached to the same INSERT statement.
var ErrConflictingInsertSource = errors.New("gooq: INSERT cannot combine VALUES rows with a SELECT source")
