package gooq

import (
	"context"
	"database/sql"
	"maps"
	"sync/atomic"
	"time"
)

// RenderMapping rewrites schema and table identifiers during SQL rendering,
// supporting multi-tenant schemas or table-name routing without changing query
// definitions.
type RenderMapping struct {
	Schemas map[string]string
	Tables  map[string]string
}

func cloneRenderMapping(m RenderMapping) RenderMapping {
	var out RenderMapping
	if len(m.Schemas) > 0 {
		out.Schemas = maps.Clone(m.Schemas)
	}
	if len(m.Tables) > 0 {
		out.Tables = maps.Clone(m.Tables)
	}
	return out
}

// ExecuteEvent describes a single SQL execution observed by an ExecuteHook.
type ExecuteEvent struct {
	SQL      string
	Args     []any
	Dialect  Dialect
	IsQuery  bool
	Duration time.Duration
	Err      error
}

// ExecuteHook observes SQL queries and statements executed through a *DB.
// Before hooks run in registration order and may return a derived context;
// After hooks run in reverse (LIFO) order with the elapsed duration and
// translated error.
type ExecuteHook interface {
	Before(ctx context.Context, ev ExecuteEvent) context.Context
	After(ctx context.Context, ev ExecuteEvent)
}

// ExecuteHookFuncs adapts plain functions to ExecuteHook. Either callback may
// be nil.
type ExecuteHookFuncs struct {
	BeforeFunc func(ctx context.Context, ev ExecuteEvent) context.Context
	AfterFunc  func(ctx context.Context, ev ExecuteEvent)
}

func (f ExecuteHookFuncs) Before(ctx context.Context, ev ExecuteEvent) context.Context {
	if f.BeforeFunc == nil {
		return ctx
	}
	return f.BeforeFunc(ctx, ev)
}

func (f ExecuteHookFuncs) After(ctx context.Context, ev ExecuteEvent) {
	if f.AfterFunc != nil {
		f.AfterFunc(ctx, ev)
	}
}

// DBOption configures a *DB constructed with New.
type DBOption func(*DB)

// WithHooks registers one or more ExecuteHook observers on a *DB. Nil hooks
// are ignored.
func WithHooks(hooks ...ExecuteHook) DBOption {
	return func(db *DB) {
		for _, h := range hooks {
			if !isNilInterface(h) {
				db.hooks = append(db.hooks, h)
			}
		}
	}
}

// WithRenderMapping configures schema and table identifier rewriting on a *DB.
func WithRenderMapping(m RenderMapping) DBOption {
	copied := cloneRenderMapping(m)
	return func(db *DB) {
		db.mapping = cloneRenderMapping(copied)
	}
}

// DB wraps a Querier (such as *sql.DB, *sql.Tx, or *sql.Conn) together with a
// Dialect, ExecuteHooks, RenderMapping, and automatic nested-savepoint
// transaction support. *DB implements Querier, so any gooq query executes
// against it directly while automatically inheriting its dialect, identifier
// mapping, hooks, and error translation.
type DB struct {
	querier     Querier
	dialect     Dialect
	hooks       []ExecuteHook
	mapping     RenderMapping
	txDepth     int
	spCounter   *atomic.Uint64
	childActive *atomic.Bool
}

// New creates a *DB bound to q and dialect d (defaulting to Postgres when d is
// nil).
func New(q Querier, d Dialect, opts ...DBOption) *DB {
	if d == nil {
		d = Postgres()
	}
	db := &DB{
		querier:     q,
		dialect:     d,
		childActive: &atomic.Bool{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(db)
		}
	}
	return db
}

func (db *DB) clone() *DB {
	cp := *db
	cp.hooks = append([]ExecuteHook(nil), db.hooks...)
	cp.mapping = cloneRenderMapping(db.mapping)
	// Preserve childActive on WithHooks/WithRenderMapping clones inside the same
	// tx level so sibling clones cannot bypass concurrent-savepoint detection.
	if cp.childActive == nil {
		cp.childActive = &atomic.Bool{}
	}
	return &cp
}

// Dialect returns the dialect bound to this *DB (or Postgres when db is nil).
func (db *DB) Dialect() Dialect {
	if db == nil || db.dialect == nil {
		return Postgres()
	}
	return db.dialect
}

// Querier returns the underlying Querier handle (or nil when db is nil).
func (db *DB) Querier() Querier {
	if db == nil {
		return nil
	}
	return db.querier
}

// WithHooks returns a shallow copy of db with additional ExecuteHooks appended.
func (db *DB) WithHooks(hooks ...ExecuteHook) *DB {
	if db == nil {
		return New(nil, Postgres(), WithHooks(hooks...))
	}
	cp := db.clone()
	WithHooks(hooks...)(cp)
	return cp
}

// WithRenderMapping returns a copy of db with the given RenderMapping applied.
func (db *DB) WithRenderMapping(m RenderMapping) *DB {
	if db == nil {
		return New(nil, Postgres(), WithRenderMapping(m))
	}
	cp := db.clone()
	cp.mapping = cloneRenderMapping(m)
	return cp
}

func (db *DB) dialectForQuery() Dialect {
	if db == nil {
		return nil
	}
	return db.dialect
}

func (db *DB) renderMapping() RenderMapping {
	if db == nil {
		return RenderMapping{}
	}
	return db.mapping
}

// SQL renders stmt using this *DB's dialect (unless stmt explicitly set a
// dialect via Using) and RenderMapping.
func (db *DB) SQL(stmt Statement) (string, []any, error) {
	if db == nil {
		return "", nil, ErrNilDB
	}
	if isNilNode(stmt) {
		return "", nil, ErrNilOperand
	}
	return renderForQuerier(db, stmt)
}

func (db *DB) runBefore(ctx context.Context, ev ExecuteEvent) context.Context {
	for _, h := range db.hooks {
		if next := h.Before(ctx, ev); next != nil {
			ctx = next
		}
	}
	return ctx
}

func (db *DB) runAfter(ctx context.Context, ev ExecuteEvent) {
	for i := len(db.hooks) - 1; i >= 0; i-- {
		db.hooks[i].After(ctx, ev)
	}
}

// QueryContext executes a query against the underlying Querier, invoking
// registered ExecuteHooks and translating driver errors via TranslateError.
func (db *DB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if db == nil || isNilInterface(db.querier) {
		return nil, ErrNilDB
	}
	ev := ExecuteEvent{
		SQL:     query,
		Args:    append([]any(nil), args...),
		Dialect: db.Dialect(),
		IsQuery: true,
	}
	ctx = db.runBefore(ctx, ev)
	start := time.Now()
	rows, err := db.querier.QueryContext(ctx, query, args...)
	ev.Duration = time.Since(start)
	ev.Err = TranslateError(err)
	// Close rows if an After hook panics so the connection never leaks.
	afterDone := false
	defer func() {
		if !afterDone && rows != nil {
			_ = rows.Close()
		}
	}()
	db.runAfter(ctx, ev)
	afterDone = true
	return rows, ev.Err
}

// ExecContext executes a statement against the underlying Querier, invoking
// registered ExecuteHooks and translating driver errors via TranslateError.
func (db *DB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if db == nil || isNilInterface(db.querier) {
		return nil, ErrNilDB
	}
	ev := ExecuteEvent{
		SQL:     query,
		Args:    append([]any(nil), args...),
		Dialect: db.Dialect(),
		IsQuery: false,
	}
	ctx = db.runBefore(ctx, ev)
	start := time.Now()
	res, err := db.querier.ExecContext(ctx, query, args...)
	ev.Duration = time.Since(start)
	ev.Err = TranslateError(err)
	db.runAfter(ctx, ev)
	return res, ev.Err
}

type renderTarget interface {
	dialectForQuery() Dialect
	renderMapping() RenderMapping
}

type querierStatement interface {
	sqlForQuerier(q Querier) (string, []any, error)
}

func resolveDialectAndMapping(q Querier, d Dialect, explicit bool) (Dialect, RenderMapping) {
	dialect := d
	var mapping RenderMapping
	if rt, ok := q.(renderTarget); ok && !isNilInterface(rt) {
		mapping = rt.renderMapping()
		if !explicit && rt.dialectForQuery() != nil {
			dialect = rt.dialectForQuery()
		}
	}
	if dialect == nil {
		dialect = Postgres()
	}
	return dialect, mapping
}

func renderForQuerier(q Querier, stmt Statement) (string, []any, error) {
	if isNilNode(stmt) {
		return "", nil, ErrNilOperand
	}
	if qs, ok := stmt.(querierStatement); ok {
		return qs.sqlForQuerier(q)
	}
	return stmt.SQL()
}
