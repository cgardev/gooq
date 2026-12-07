package gooq

import (
	"strconv"
	"strings"
)

// aggNode renders an aggregate function with optional WITHIN GROUP (ORDER BY ...)
// and FILTER (WHERE ...) clauses.
type aggNode struct {
	fn          *funcNode
	withinGroup []node
	filter      node
	err         error
}

func (a *aggNode) clone() *aggNode {
	if a == nil {
		return &aggNode{}
	}
	cp := *a
	if a.fn != nil {
		cp.fn = a.fn.clone()
	}
	cp.withinGroup = append([]node(nil), a.withinGroup...)
	return &cp
}

func (a *aggNode) render(b *builder) {
	if a.err != nil {
		b.setError(a.err)
		return
	}
	if a.fn == nil {
		b.setError(ErrNilOperand)
		return
	}
	if b.dialect.Name() == "sqlite" && a.fn.distinct && len(a.fn.args) > 1 {
		b.setError(ErrDistinctAggUnsupported)
		return
	}
	if len(a.withinGroup) > 0 {
		if b.dialect.Name() == "sqlite" {
			b.setError(ErrWithinGroupUnsupported)
			return
		}
		a.fn.render(b)
		b.writeString(" WITHIN GROUP (ORDER BY ")
		renderList(b, a.withinGroup)
		b.writeString(")")
	} else {
		a.fn.render(b)
	}
	if a.filter != nil {
		b.writeString(" FILTER (WHERE ")
		a.filter.render(b)
		b.writeString(")")
	}
}

// AggregateField is a typed SQL aggregate expression implementing Field[T] while
// supporting FILTER (WHERE ...) and windowing via Over, OverWindow, and OverName.
type AggregateField[T any] struct {
	field[T]
	agg *aggNode
}

func newAggregateField[T any](agg *aggNode, name string) AggregateField[T] {
	return AggregateField[T]{
		field: field[T]{expr: agg, name: name},
		agg:   agg,
	}
}

// FilterWhere attaches or extends a FILTER (WHERE condition) clause on the
// aggregate expression using copy-on-write cloning. Supported natively on both
// PostgreSQL and SQLite.
func (a AggregateField[T]) FilterWhere(c Condition) AggregateField[T] {
	cp := a.agg.clone()
	if isNilNode(c) {
		if cp.err == nil {
			cp.err = ErrNilOperand
		}
		return newAggregateField[T](cp, a.name)
	}
	cp.filter = combineBool(cp.filter, "AND", c)
	return newAggregateField[T](cp, a.name)
}

// Over begins a window specification over this aggregate expression, turning it
// into a windowed aggregate (for example SUM(x) FILTER (WHERE ...) OVER (...)).
func (a AggregateField[T]) Over() *OverBuilder[T] {
	return &OverBuilder[T]{
		fn:   a.agg.clone(),
		spec: &windowSpec{},
		name: a.name,
	}
}

// OverWindow applies a reusable WindowSpec to this aggregate expression.
func (a AggregateField[T]) OverWindow(w WindowSpec) Expr[T] {
	return Expr[T]{field: field[T]{
		expr: &overNode{fn: a.agg.clone(), spec: w.spec.clone()},
		name: a.name,
	}}
}

// OverName applies a named WINDOW clause (declared via Select.Window) to this
// aggregate expression.
func (a AggregateField[T]) OverName(name string) Expr[T] {
	return Expr[T]{field: field[T]{
		expr: newNamedOverNode(a.agg.clone(), name),
		name: a.name,
	}}
}

// StringAggField is a STRING_AGG aggregate expression that additionally supports
// intra-aggregate ORDER BY and DISTINCT.
type StringAggField struct {
	AggregateField[string]
}

// StringAgg returns STRING_AGG(field, delim) as a StringAggField. Both
// PostgreSQL and SQLite (3.44+) support STRING_AGG including intra-aggregate
// ORDER BY and FILTER (WHERE ...).
func StringAgg(f AnyField, delim string) StringAggField {
	if isNilNode(f) {
		return StringAggField{AggregateField: newAggregateField[string](&aggNode{err: ErrNilOperand}, "string_agg")}
	}
	agg := &aggNode{fn: &funcNode{name: "STRING_AGG", args: []node{f, bindOf(delim)}}}
	return StringAggField{AggregateField: newAggregateField[string](agg, "string_agg")}
}

// Distinct adds DISTINCT inside STRING_AGG(DISTINCT ...).
func (s StringAggField) Distinct() StringAggField {
	cp := s.agg.clone()
	if cp.fn != nil {
		cp.fn.distinct = true
	}
	return StringAggField{AggregateField: newAggregateField[string](cp, s.name)}
}

// OrderBy appends intra-aggregate ORDER BY terms to STRING_AGG.
func (s StringAggField) OrderBy(orders ...OrderField) StringAggField {
	cp := s.agg.clone()
	if cp.fn == nil {
		return StringAggField{AggregateField: newAggregateField[string](cp, s.name)}
	}
	for _, ord := range orders {
		if isNilNode(ord) {
			if cp.err == nil {
				cp.err = ErrNilOperand
			}
			return StringAggField{AggregateField: newAggregateField[string](cp, s.name)}
		}
		cp.fn.orderBy = append(cp.fn.orderBy, ord)
	}
	return StringAggField{AggregateField: newAggregateField[string](cp, s.name)}
}

// FilterWhere attaches or extends a FILTER (WHERE condition) clause while
// preserving the StringAggField type.
func (s StringAggField) FilterWhere(c Condition) StringAggField {
	return StringAggField{AggregateField: s.AggregateField.FilterWhere(c)}
}

// WithinGroup builds a PostgreSQL ordered-set aggregate:
// "fnName(args...) WITHIN GROUP (ORDER BY orders...)". On SQLite rendering
// fails with ErrWithinGroupUnsupported.
func WithinGroup[T any](fnName string, args []AnyField, orders ...OrderField) AggregateField[T] {
	fnName = strings.TrimSpace(fnName)
	if fnName == "" || len(orders) == 0 {
		return newAggregateField[T](&aggNode{err: ErrNilOperand}, "within_group")
	}
	argNodes := make([]node, len(args))
	for i, a := range args {
		if isNilNode(a) {
			return newAggregateField[T](&aggNode{err: ErrNilOperand}, strings.ToLower(fnName))
		}
		argNodes[i] = a
	}
	ordNodes := make([]node, len(orders))
	for i, o := range orders {
		if isNilNode(o) {
			return newAggregateField[T](&aggNode{err: ErrNilOperand}, strings.ToLower(fnName))
		}
		ordNodes[i] = o
	}
	agg := &aggNode{
		fn:          &funcNode{name: fnName, args: argNodes},
		withinGroup: ordNodes,
	}
	return newAggregateField[T](agg, strings.ToLower(fnName))
}

// FrameBound represents one endpoint of a SQL window frame clause (ROWS, RANGE,
// or GROUPS).
type FrameBound struct {
	sql string
	err error
}

// UnboundedPreceding returns UNBOUNDED PRECEDING.
func UnboundedPreceding() FrameBound { return FrameBound{sql: "UNBOUNDED PRECEDING"} }

// CurrentRow returns CURRENT ROW.
func CurrentRow() FrameBound { return FrameBound{sql: "CURRENT ROW"} }

// UnboundedFollowing returns UNBOUNDED FOLLOWING.
func UnboundedFollowing() FrameBound { return FrameBound{sql: "UNBOUNDED FOLLOWING"} }

// Preceding returns "<n> PRECEDING". Negative offsets record ErrInvalidFrameBound.
func Preceding(n int) FrameBound {
	if n < 0 {
		return FrameBound{err: ErrInvalidFrameBound}
	}
	return FrameBound{sql: strconv.Itoa(n) + " PRECEDING"}
}

// Following returns "<n> FOLLOWING". Negative offsets record ErrInvalidFrameBound.
func Following(n int) FrameBound {
	if n < 0 {
		return FrameBound{err: ErrInvalidFrameBound}
	}
	return FrameBound{sql: strconv.Itoa(n) + " FOLLOWING"}
}

func (fb FrameBound) render(b *builder) {
	if fb.err != nil {
		b.setError(fb.err)
		return
	}
	if fb.sql == "" {
		b.setError(ErrInvalidFrameBound)
		return
	}
	b.writeString(fb.sql)
}

type windowFrameNode struct {
	unit    string
	start   FrameBound
	end     FrameBound
	between bool
	raw     string
}

func (f *windowFrameNode) render(b *builder) {
	if f.raw != "" {
		b.writeString(f.raw)
		return
	}
	b.writeString(f.unit)
	if f.between {
		b.writeString(" BETWEEN ")
		f.start.render(b)
		b.writeString(" AND ")
		f.end.render(b)
		return
	}
	b.writeString(" ")
	f.start.render(b)
}

type windowSpec struct {
	partitionBy []node
	orderBy     []node
	frame       *windowFrameNode
	err         error
}

func (w *windowSpec) clone() *windowSpec {
	if w == nil {
		return &windowSpec{}
	}
	cp := *w
	cp.partitionBy = append([]node(nil), w.partitionBy...)
	cp.orderBy = append([]node(nil), w.orderBy...)
	if w.frame != nil {
		fc := *w.frame
		cp.frame = &fc
	}
	return &cp
}

func (w *windowSpec) renderBody(b *builder) {
	if w == nil {
		return
	}
	if w.err != nil {
		b.setError(w.err)
		return
	}
	wrote := false
	if len(w.partitionBy) > 0 {
		b.writeString("PARTITION BY ")
		renderList(b, w.partitionBy)
		wrote = true
	}
	if len(w.orderBy) > 0 {
		if wrote {
			b.writeString(" ")
		}
		b.writeString("ORDER BY ")
		renderList(b, w.orderBy)
		wrote = true
	}
	if w.frame != nil {
		if wrote {
			b.writeString(" ")
		}
		w.frame.render(b)
	}
}

func (w *windowSpec) addPartitionBy(fields []AnyField) *windowSpec {
	cp := w.clone()
	for _, f := range fields {
		if isNilNode(f) {
			if cp.err == nil {
				cp.err = ErrNilOperand
			}
			return cp
		}
		cp.partitionBy = append(cp.partitionBy, f)
	}
	return cp
}

func (w *windowSpec) addOrderBy(orders []OrderField) *windowSpec {
	cp := w.clone()
	for _, ord := range orders {
		if isNilNode(ord) {
			if cp.err == nil {
				cp.err = ErrNilOperand
			}
			return cp
		}
		cp.orderBy = append(cp.orderBy, ord)
	}
	return cp
}

func (w *windowSpec) withRawFrame(frame string) *windowSpec {
	cp := w.clone()
	if frame == "" {
		cp.frame = nil
	} else {
		cp.frame = &windowFrameNode{raw: frame}
	}
	return cp
}

func (w *windowSpec) withFrame(unit string, start FrameBound) *windowSpec {
	cp := w.clone()
	cp.frame = &windowFrameNode{unit: unit, start: start}
	return cp
}

func (w *windowSpec) withFrameBetween(unit string, start, end FrameBound) *windowSpec {
	cp := w.clone()
	cp.frame = &windowFrameNode{unit: unit, start: start, end: end, between: true}
	return cp
}

// WindowSpec is an immutable, reusable SQL window specification usable with
// OverWindow or named SELECT ... WINDOW clauses.
type WindowSpec struct {
	spec *windowSpec
}

// NewWindow begins an empty reusable WindowSpec.
func NewWindow() WindowSpec {
	return WindowSpec{spec: &windowSpec{}}
}

func (w WindowSpec) PartitionBy(fields ...AnyField) WindowSpec {
	return WindowSpec{spec: w.spec.addPartitionBy(fields)}
}

func (w WindowSpec) OrderBy(orders ...OrderField) WindowSpec {
	return WindowSpec{spec: w.spec.addOrderBy(orders)}
}

func (w WindowSpec) Frame(frame string) WindowSpec {
	return WindowSpec{spec: w.spec.withRawFrame(frame)}
}

func (w WindowSpec) Rows(start FrameBound) WindowSpec {
	return WindowSpec{spec: w.spec.withFrame("ROWS", start)}
}

func (w WindowSpec) Range(start FrameBound) WindowSpec {
	return WindowSpec{spec: w.spec.withFrame("RANGE", start)}
}

func (w WindowSpec) Groups(start FrameBound) WindowSpec {
	return WindowSpec{spec: w.spec.withFrame("GROUPS", start)}
}

func (w WindowSpec) RowsBetween(start, end FrameBound) WindowSpec {
	return WindowSpec{spec: w.spec.withFrameBetween("ROWS", start, end)}
}

func (w WindowSpec) RangeBetween(start, end FrameBound) WindowSpec {
	return WindowSpec{spec: w.spec.withFrameBetween("RANGE", start, end)}
}

func (w WindowSpec) GroupsBetween(start, end FrameBound) WindowSpec {
	return WindowSpec{spec: w.spec.withFrameBetween("GROUPS", start, end)}
}

// windowDef pairs a named window identifier with its specification inside a
// SELECT ... WINDOW clause.
type windowDef struct {
	name string
	spec *windowSpec
}

// overNode renders a window function call followed by its OVER (...) or
// OVER "name" clause.
type overNode struct {
	fn         node
	spec       *windowSpec
	windowName string
	err        error
}

func newNamedOverNode(fn node, name string) *overNode {
	if strings.TrimSpace(name) == "" {
		return &overNode{fn: fn, err: ErrInvalidWindowName}
	}
	return &overNode{fn: fn, windowName: name}
}

func (o *overNode) render(b *builder) {
	if o.err != nil {
		b.setError(o.err)
		return
	}
	if isNilNode(o.fn) {
		b.setError(ErrNilOperand)
		return
	}
	if agg, ok := o.fn.(*aggNode); ok {
		if len(agg.withinGroup) > 0 || (agg.fn != nil && (agg.fn.distinct || len(agg.fn.orderBy) > 0)) {
			b.setError(ErrWindowAggModifierUnsupported)
			return
		}
	}
	o.fn.render(b)
	if o.windowName != "" {
		b.writeString(" OVER ")
		b.writeIdentifier(o.windowName)
		return
	}
	b.writeString(" OVER (")
	o.spec.renderBody(b)
	b.writeString(")")
}

// WindowField is a window-function expression awaiting its window specification.
type WindowField[T any] struct {
	fn   node
	name string
}

// Over begins the window specification for this window function.
func (w WindowField[T]) Over() *OverBuilder[T] {
	return &OverBuilder[T]{
		fn:   w.fn,
		spec: &windowSpec{},
		name: w.name,
	}
}

// OverWindow applies a reusable WindowSpec directly to this window function.
func (w WindowField[T]) OverWindow(spec WindowSpec) Field[T] {
	return field[T]{expr: &overNode{fn: w.fn, spec: spec.spec.clone()}, name: w.name}
}

// OverName applies a named WINDOW clause directly to this window function.
func (w WindowField[T]) OverName(name string) Field[T] {
	return field[T]{expr: newNamedOverNode(w.fn, name), name: w.name}
}

// OverBuilder accumulates the PARTITION BY, ORDER BY, and frame components of a
// window specification using copy-on-write cloning so branching a shared builder
// never mutates earlier variants.
type OverBuilder[T any] struct {
	fn   node
	spec *windowSpec
	name string
}

func (o *OverBuilder[T]) withSpec(spec *windowSpec) *OverBuilder[T] {
	if o == nil {
		return &OverBuilder[T]{spec: spec}
	}
	return &OverBuilder[T]{fn: o.fn, spec: spec, name: o.name}
}

func (o *OverBuilder[T]) baseSpec() *windowSpec {
	if o == nil {
		return &windowSpec{}
	}
	return o.spec
}

// PartitionBy adds one or more PARTITION BY expressions to the window
// specification.
func (o *OverBuilder[T]) PartitionBy(fields ...AnyField) *OverBuilder[T] {
	return o.withSpec(o.baseSpec().addPartitionBy(fields))
}

// OrderBy adds one or more ORDER BY terms to the window specification.
func (o *OverBuilder[T]) OrderBy(orders ...OrderField) *OverBuilder[T] {
	return o.withSpec(o.baseSpec().addOrderBy(orders))
}

// Frame sets a verbatim frame clause on the window specification.
func (o *OverBuilder[T]) Frame(frame string) *OverBuilder[T] {
	return o.withSpec(o.baseSpec().withRawFrame(frame))
}

// Rows sets a typed "ROWS <start>" frame clause.
func (o *OverBuilder[T]) Rows(start FrameBound) *OverBuilder[T] {
	return o.withSpec(o.baseSpec().withFrame("ROWS", start))
}

// Range sets a typed "RANGE <start>" frame clause.
func (o *OverBuilder[T]) Range(start FrameBound) *OverBuilder[T] {
	return o.withSpec(o.baseSpec().withFrame("RANGE", start))
}

// Groups sets a typed "GROUPS <start>" frame clause.
func (o *OverBuilder[T]) Groups(start FrameBound) *OverBuilder[T] {
	return o.withSpec(o.baseSpec().withFrame("GROUPS", start))
}

// RowsBetween sets a typed "ROWS BETWEEN <start> AND <end>" frame clause.
func (o *OverBuilder[T]) RowsBetween(start, end FrameBound) *OverBuilder[T] {
	return o.withSpec(o.baseSpec().withFrameBetween("ROWS", start, end))
}

// RangeBetween sets a typed "RANGE BETWEEN <start> AND <end>" frame clause.
func (o *OverBuilder[T]) RangeBetween(start, end FrameBound) *OverBuilder[T] {
	return o.withSpec(o.baseSpec().withFrameBetween("RANGE", start, end))
}

// GroupsBetween sets a typed "GROUPS BETWEEN <start> AND <end>" frame clause.
func (o *OverBuilder[T]) GroupsBetween(start, end FrameBound) *OverBuilder[T] {
	return o.withSpec(o.baseSpec().withFrameBetween("GROUPS", start, end))
}

// End finalises the window specification and returns it as a typed Field[T]
// usable as a projection column.
func (o *OverBuilder[T]) End() Field[T] {
	if o == nil {
		return field[T]{expr: &errNode{err: ErrNilOperand}}
	}
	return field[T]{expr: &overNode{fn: o.fn, spec: o.spec.clone()}, name: o.name}
}

func unaryWindowNode(name string, f node) node {
	if isNilNode(f) {
		return &errNode{err: ErrNilOperand}
	}
	return &funcNode{name: name, args: []node{f}}
}

// RowNumber returns the ROW_NUMBER() window function as a WindowField[int64].
func RowNumber() WindowField[int64] {
	return WindowField[int64]{fn: &funcNode{name: "ROW_NUMBER"}, name: "row_number"}
}

// Rank returns the RANK() window function as a WindowField[int64].
func Rank() WindowField[int64] {
	return WindowField[int64]{fn: &funcNode{name: "RANK"}, name: "rank"}
}

// DenseRank returns the DENSE_RANK() window function as a WindowField[int64].
func DenseRank() WindowField[int64] {
	return WindowField[int64]{fn: &funcNode{name: "DENSE_RANK"}, name: "dense_rank"}
}

// Ntile returns the NTILE(buckets) window function as a WindowField[int64].
func Ntile(buckets int) WindowField[int64] {
	return WindowField[int64]{fn: &funcNode{name: "NTILE", args: []node{bindOf(int32(buckets))}}, name: "ntile"}
}

// PercentRank returns the PERCENT_RANK() window function as a WindowField[float64].
func PercentRank() WindowField[float64] {
	return WindowField[float64]{fn: &funcNode{name: "PERCENT_RANK"}, name: "percent_rank"}
}

// CumeDist returns the CUME_DIST() window function as a WindowField[float64].
func CumeDist() WindowField[float64] {
	return WindowField[float64]{fn: &funcNode{name: "CUME_DIST"}, name: "cume_dist"}
}

// Lead returns the LEAD(field) window function, preserving the field's type.
func Lead[T any](f Field[T]) WindowField[T] {
	return WindowField[T]{fn: unaryWindowNode("LEAD", f), name: "lead"}
}

// LeadWith returns LEAD(field, offset, defaultVal), preserving the field's type.
func LeadWith[T any](f Field[T], offset int, defaultVal T) WindowField[T] {
	if isNilNode(f) {
		return WindowField[T]{fn: &errNode{err: ErrNilOperand}, name: "lead"}
	}
	return WindowField[T]{
		fn:   &funcNode{name: "LEAD", args: []node{f, bindOf(int32(offset)), bindOf(defaultVal)}},
		name: "lead",
	}
}

// Lag returns the LAG(field) window function, preserving the field's type.
func Lag[T any](f Field[T]) WindowField[T] {
	return WindowField[T]{fn: unaryWindowNode("LAG", f), name: "lag"}
}

// LagWith returns LAG(field, offset, defaultVal), preserving the field's type.
func LagWith[T any](f Field[T], offset int, defaultVal T) WindowField[T] {
	if isNilNode(f) {
		return WindowField[T]{fn: &errNode{err: ErrNilOperand}, name: "lag"}
	}
	return WindowField[T]{
		fn:   &funcNode{name: "LAG", args: []node{f, bindOf(int32(offset)), bindOf(defaultVal)}},
		name: "lag",
	}
}

// FirstValue returns the FIRST_VALUE(field) window function, preserving the
// field's type.
func FirstValue[T any](f Field[T]) WindowField[T] {
	return WindowField[T]{fn: unaryWindowNode("FIRST_VALUE", f), name: "first_value"}
}

// LastValue returns the LAST_VALUE(field) window function, preserving the
// field's type.
func LastValue[T any](f Field[T]) WindowField[T] {
	return WindowField[T]{fn: unaryWindowNode("LAST_VALUE", f), name: "last_value"}
}

// NthValue returns the NTH_VALUE(field, n) window function, preserving the
// field's type.
func NthValue[T any](f Field[T], n int) WindowField[T] {
	if isNilNode(f) {
		return WindowField[T]{fn: &errNode{err: ErrNilOperand}, name: "nth_value"}
	}
	return WindowField[T]{
		fn:   &funcNode{name: "NTH_VALUE", args: []node{f, bindOf(int32(n))}},
		name: "nth_value",
	}
}

// SumOver returns the SUM(field) aggregate evaluated as a window function.
func SumOver[T any](f Field[T]) WindowField[T] {
	return WindowField[T]{fn: unaryWindowNode("SUM", f), name: "sum"}
}

// AvgOver returns the AVG(field) aggregate evaluated as a window function.
func AvgOver[T any](f Field[T]) WindowField[float64] {
	return WindowField[float64]{fn: unaryWindowNode("AVG", f), name: "avg"}
}

// CountOver returns the COUNT(field) aggregate evaluated as a window function.
func CountOver(f AnyField) WindowField[int64] {
	return WindowField[int64]{fn: unaryWindowNode("COUNT", f), name: "count"}
}
