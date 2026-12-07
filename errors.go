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

// ErrNilDB is returned when a *DB or transaction helper is invoked with a nil
// database or Querier.
var ErrNilDB = errors.New("gooq: database handle must not be nil")

// ErrNestedTxOptions is returned when non-nil sql.TxOptions are supplied to a
// nested transaction (SAVEPOINT), because SQL savepoints cannot change the
// enclosing transaction's isolation level or read-only mode.
var ErrNestedTxOptions = errors.New("gooq: nested savepoint transactions cannot override sql.TxOptions")

// ErrTxUnsupported is returned when *DB.Tx is called on a Querier that does not
// implement BeginTx and is not an active *sql.Tx.
var ErrTxUnsupported = errors.New("gooq: underlying Querier does not support BeginTx")

// ErrConcurrentSavepoint is returned when a second nested Tx is started
// concurrently on the same transactional *DB while an earlier sibling savepoint
// is still active.
var ErrConcurrentSavepoint = errors.New("gooq: concurrent sibling savepoint on the same transaction")

// ErrUnsupportedInlineValue is recorded when Inline or SQLInlined encounters a
// value that cannot be safely formatted as an inline SQL literal (such as NaN,
// Inf, a NUL byte, or an unsupported Go type).
var ErrUnsupportedInlineValue = errors.New("gooq: value cannot be formatted as an inline SQL literal")

// ErrInvalidChunkSize is returned by BulkInsert when a non-positive chunk size
// is configured.
var ErrInvalidChunkSize = errors.New("gooq: bulk insert chunk size must be positive")

// ErrUniqueViolation is returned when the database reports a UNIQUE or PRIMARY
// KEY constraint violation (PostgreSQL 23505, SQLite 2067/1555/2579).
var ErrUniqueViolation = errors.New("gooq: unique constraint violation")

// ErrForeignKeyViolation is returned when the database reports a FOREIGN KEY
// constraint violation (PostgreSQL 23503, SQLite 787).
var ErrForeignKeyViolation = errors.New("gooq: foreign key constraint violation")

// ErrNotNullViolation is returned when the database reports a NOT NULL
// constraint violation (PostgreSQL 23502, SQLite 1299).
var ErrNotNullViolation = errors.New("gooq: not-null constraint violation")

// ErrCheckViolation is returned when the database reports a CHECK constraint
// violation (PostgreSQL 23514, SQLite 275).
var ErrCheckViolation = errors.New("gooq: check constraint violation")

// ErrSerializationFailure is returned when the database reports a serialization
// failure or lock contention (PostgreSQL 40001, SQLite BUSY/LOCKED).
var ErrSerializationFailure = errors.New("gooq: serialization failure")

// ErrDeadlock is returned when the database reports a deadlock (PostgreSQL
// 40P01).
var ErrDeadlock = errors.New("gooq: deadlock detected")

// ErrWithinGroupUnsupported is recorded when a WITHIN GROUP ordered-set
// aggregate is rendered for a dialect that does not support it (SQLite).
var ErrWithinGroupUnsupported = errors.New("gooq: WITHIN GROUP ordered-set aggregates are not supported by this dialect")

// ErrInvalidFrameBound is recorded when a window frame bound has a negative
// offset or is an uninitialized zero FrameBound.
var ErrInvalidFrameBound = errors.New("gooq: window frame bound must be valid and non-negative")

// ErrInvalidWindowName is recorded when a named WINDOW clause or OVER window
// reference receives an empty window name.
var ErrInvalidWindowName = errors.New("gooq: window name must not be empty")

// ErrJSONBOpUnsupported is recorded when a PostgreSQL-only JSONB operator
// (@>, <@, ?, ?|, ?&, ||, -, #>, #>>) is rendered for a dialect that does not
// support it (SQLite).
var ErrJSONBOpUnsupported = errors.New("gooq: PostgreSQL JSONB operators are not supported by this dialect")

// ErrArrayUnsupported is recorded when a PostgreSQL array expression or
// operator is rendered for a dialect that does not support arrays (SQLite).
var ErrArrayUnsupported = errors.New("gooq: PostgreSQL array expressions are not supported by this dialect")

// ErrNilConverter is recorded when ConvertedField receives a nil Converter.
var ErrNilConverter = errors.New("gooq: converter must not be nil")

// ErrInvalidSQLType is recorded when CastType receives an empty SQL type name.
var ErrInvalidSQLType = errors.New("gooq: SQL type name must not be empty")

// ErrDistinctAggUnsupported is recorded when a multi-argument DISTINCT
// aggregate (such as STRING_AGG(DISTINCT x, delim)) is rendered for a dialect
// that forbids multi-argument DISTINCT aggregates (SQLite).
var ErrDistinctAggUnsupported = errors.New("gooq: multi-argument DISTINCT aggregates are not supported by this dialect")

// ErrWindowAggModifierUnsupported is recorded when an aggregate using DISTINCT,
// intra-aggregate ORDER BY, or WITHIN GROUP is combined with an OVER window
// clause, which SQL forbids.
var ErrWindowAggModifierUnsupported = errors.New("gooq: windowed aggregates cannot use DISTINCT, intra-aggregate ORDER BY, or WITHIN GROUP")

// ErrInvalidAlias is recorded when a CTE name, derived table alias, or column
// alias required by SQL grammar is empty.
var ErrInvalidAlias = errors.New("gooq: alias or CTE name must not be empty")

// ErrEmptyWith is recorded when a WITH clause is built with no CTEs.
var ErrEmptyWith = errors.New("gooq: WITH clause requires at least one CTE")

// ErrLateralUnsupported is recorded when a LATERAL join is rendered for a
// dialect that does not support it (SQLite).
var ErrLateralUnsupported = errors.New("gooq: LATERAL joins are not supported by this dialect")

// ErrDistinctOnUnsupported is recorded when SELECT DISTINCT ON is rendered for
// a dialect that does not support it (SQLite).
var ErrDistinctOnUnsupported = errors.New("gooq: SELECT DISTINCT ON is not supported by this dialect")

// ErrInvalidForeignKey is recorded when OnKey receives empty or mismatched
// ForeignKeyMeta.
var ErrInvalidForeignKey = errors.New("gooq: foreign key metadata must have non-empty matching columns and RefTable")

// ErrWithTiesUnsupported is recorded when FETCH FIRST ... WITH TIES is rendered
// for a dialect that does not support it (SQLite).
var ErrWithTiesUnsupported = errors.New("gooq: FETCH FIRST ... WITH TIES is not supported by this dialect")

// ErrWithTiesRequiresLimit is recorded when WithTies is used without a LIMIT.
var ErrWithTiesRequiresLimit = errors.New("gooq: WithTies requires a LIMIT clause")

// ErrTruncateOptionUnsupported is recorded when PostgreSQL-only TRUNCATE options
// (Cascade, Restrict, RestartIdentity, ContinueIdentity) are rendered for a
// dialect that does not support TRUNCATE (SQLite).
var ErrTruncateOptionUnsupported = errors.New("gooq: TRUNCATE options are not supported by this dialect")

// ErrExplainOptionUnsupported is recorded when PostgreSQL-only EXPLAIN options
// (Analyze, Buffers, Costs, or a non-TEXT Format) are rendered for a dialect
// that does not support them (SQLite), or when an unrecognized ExplainFormat
// is supplied.
var ErrExplainOptionUnsupported = errors.New("gooq: EXPLAIN option is not supported by this dialect")

// ErrMergeUnsupported is recorded when MERGE INTO is rendered for a dialect
// that does not support it (SQLite).
var ErrMergeUnsupported = errors.New("gooq: MERGE INTO is not supported by this dialect")

// ErrEmptyMerge is recorded when a MERGE statement has no WHEN clauses.
var ErrEmptyMerge = errors.New("gooq: MERGE statement requires at least one WHEN clause")

// ErrNonWritableTable is recorded when a CTE or DerivedTable is passed as the
// target of a write statement (INSERT, UPDATE, DELETE, MERGE, or TRUNCATE).
var ErrNonWritableTable = errors.New("gooq: CTE or derived table cannot be used as a write target")

// ErrWithTiesRequiresOrderBy is recorded when WithTies is used without an
// ORDER BY clause.
var ErrWithTiesRequiresOrderBy = errors.New("gooq: WithTies requires an ORDER BY clause")
