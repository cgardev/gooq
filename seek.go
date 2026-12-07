package gooq

import "strconv"

type tupleNode struct {
	items []node
}

func (t *tupleNode) render(b *builder) {
	b.writeString("(")
	renderList(b, t.items)
	b.writeString(")")
}

type tupleInNode struct {
	left    *tupleNode
	rows    []*tupleNode
	negated bool
}

func (n *tupleInNode) render(b *builder) {
	if len(n.rows) == 0 {
		if n.negated {
			b.writeString("1 = 1")
		} else {
			b.writeString("1 = 0")
		}
		return
	}
	n.left.render(b)
	if n.negated {
		b.writeString(" NOT IN (")
	} else {
		b.writeString(" IN (")
	}
	for i, r := range n.rows {
		if i > 0 {
			b.writeString(", ")
		}
		r.render(b)
	}
	b.writeString(")")
}

func bindForField(f node, v any) node {
	if fb, ok := f.(fieldBinder); ok {
		return fb.bindValue(v)
	}
	return bindOf(v)
}

func makeTupleCmp(fields []node, op string, vals []any) Condition {
	for _, f := range fields {
		if isNilNode(f) {
			return newCondition(&errNode{err: ErrNilOperand})
		}
	}
	bound := make([]node, len(vals))
	for i, v := range vals {
		bound[i] = bindForField(fields[i], v)
	}
	return newCondition(&binaryPredicate{
		left:  &tupleNode{items: fields},
		op:    op,
		right: &tupleNode{items: bound},
	})
}

func makeTupleFieldCmp(left, right []node, op string) Condition {
	for _, f := range left {
		if isNilNode(f) {
			return newCondition(&errNode{err: ErrNilOperand})
		}
	}
	for _, f := range right {
		if isNilNode(f) {
			return newCondition(&errNode{err: ErrNilOperand})
		}
	}
	return newCondition(&binaryPredicate{
		left:  &tupleNode{items: left},
		op:    op,
		right: &tupleNode{items: right},
	})
}

func makeTupleIn(fields []node, tuples [][]any, negated bool) Condition {
	for _, f := range fields {
		if isNilNode(f) {
			return newCondition(&errNode{err: ErrNilOperand})
		}
	}
	rows := make([]*tupleNode, len(tuples))
	for i, tup := range tuples {
		items := make([]node, len(tup))
		for j, v := range tup {
			items[j] = bindForField(fields[j], v)
		}
		rows[i] = &tupleNode{items: items}
	}
	return newCondition(&tupleInNode{left: &tupleNode{items: fields}, rows: rows, negated: negated})
}

// RowTuple2 represents a 2-column SQL row value "(f1, f2)" supporting tuple
// comparisons and IN membership predicates.
type RowTuple2[T1, T2 any] struct {
	f1 Field[T1]
	f2 Field[T2]
}

// Row2 builds a 2-column SQL row value tuple "(f1, f2)".
func Row2[T1, T2 any](f1 Field[T1], f2 Field[T2]) RowTuple2[T1, T2] {
	return RowTuple2[T1, T2]{f1: f1, f2: f2}
}

func (r RowTuple2[T1, T2]) fields() []node { return []node{r.f1, r.f2} }

func (r RowTuple2[T1, T2]) EQ(v1 T1, v2 T2) Condition {
	return makeTupleCmp(r.fields(), "=", []any{v1, v2})
}
func (r RowTuple2[T1, T2]) NE(v1 T1, v2 T2) Condition {
	return makeTupleCmp(r.fields(), "<>", []any{v1, v2})
}
func (r RowTuple2[T1, T2]) GT(v1 T1, v2 T2) Condition {
	return makeTupleCmp(r.fields(), ">", []any{v1, v2})
}
func (r RowTuple2[T1, T2]) GE(v1 T1, v2 T2) Condition {
	return makeTupleCmp(r.fields(), ">=", []any{v1, v2})
}
func (r RowTuple2[T1, T2]) LT(v1 T1, v2 T2) Condition {
	return makeTupleCmp(r.fields(), "<", []any{v1, v2})
}
func (r RowTuple2[T1, T2]) LE(v1 T1, v2 T2) Condition {
	return makeTupleCmp(r.fields(), "<=", []any{v1, v2})
}

func (r RowTuple2[T1, T2]) EQRow(o RowTuple2[T1, T2]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "=")
}
func (r RowTuple2[T1, T2]) NERow(o RowTuple2[T1, T2]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "<>")
}
func (r RowTuple2[T1, T2]) GTRow(o RowTuple2[T1, T2]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), ">")
}
func (r RowTuple2[T1, T2]) GERow(o RowTuple2[T1, T2]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), ">=")
}
func (r RowTuple2[T1, T2]) LTRow(o RowTuple2[T1, T2]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "<")
}
func (r RowTuple2[T1, T2]) LERow(o RowTuple2[T1, T2]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "<=")
}

func (r RowTuple2[T1, T2]) In(tuples ...Record2[T1, T2]) Condition {
	rows := make([][]any, len(tuples))
	for i, t := range tuples {
		rows[i] = []any{t.V1, t.V2}
	}
	return makeTupleIn(r.fields(), rows, false)
}

func (r RowTuple2[T1, T2]) NotIn(tuples ...Record2[T1, T2]) Condition {
	rows := make([][]any, len(tuples))
	for i, t := range tuples {
		rows[i] = []any{t.V1, t.V2}
	}
	return makeTupleIn(r.fields(), rows, true)
}

// RowTuple3 represents a 3-column SQL row value "(f1, f2, f3)".
type RowTuple3[T1, T2, T3 any] struct {
	f1 Field[T1]
	f2 Field[T2]
	f3 Field[T3]
}

// Row3 builds a 3-column SQL row value tuple "(f1, f2, f3)".
func Row3[T1, T2, T3 any](f1 Field[T1], f2 Field[T2], f3 Field[T3]) RowTuple3[T1, T2, T3] {
	return RowTuple3[T1, T2, T3]{f1: f1, f2: f2, f3: f3}
}

func (r RowTuple3[T1, T2, T3]) fields() []node { return []node{r.f1, r.f2, r.f3} }

func (r RowTuple3[T1, T2, T3]) EQ(v1 T1, v2 T2, v3 T3) Condition {
	return makeTupleCmp(r.fields(), "=", []any{v1, v2, v3})
}
func (r RowTuple3[T1, T2, T3]) NE(v1 T1, v2 T2, v3 T3) Condition {
	return makeTupleCmp(r.fields(), "<>", []any{v1, v2, v3})
}
func (r RowTuple3[T1, T2, T3]) GT(v1 T1, v2 T2, v3 T3) Condition {
	return makeTupleCmp(r.fields(), ">", []any{v1, v2, v3})
}
func (r RowTuple3[T1, T2, T3]) GE(v1 T1, v2 T2, v3 T3) Condition {
	return makeTupleCmp(r.fields(), ">=", []any{v1, v2, v3})
}
func (r RowTuple3[T1, T2, T3]) LT(v1 T1, v2 T2, v3 T3) Condition {
	return makeTupleCmp(r.fields(), "<", []any{v1, v2, v3})
}
func (r RowTuple3[T1, T2, T3]) LE(v1 T1, v2 T2, v3 T3) Condition {
	return makeTupleCmp(r.fields(), "<=", []any{v1, v2, v3})
}

func (r RowTuple3[T1, T2, T3]) In(tuples ...Record3[T1, T2, T3]) Condition {
	rows := make([][]any, len(tuples))
	for i, t := range tuples {
		rows[i] = []any{t.V1, t.V2, t.V3}
	}
	return makeTupleIn(r.fields(), rows, false)
}

func (r RowTuple3[T1, T2, T3]) NotIn(tuples ...Record3[T1, T2, T3]) Condition {
	rows := make([][]any, len(tuples))
	for i, t := range tuples {
		rows[i] = []any{t.V1, t.V2, t.V3}
	}
	return makeTupleIn(r.fields(), rows, true)
}

// RowTuple4 represents a 4-column SQL row value "(f1, f2, f3, f4)".
type RowTuple4[T1, T2, T3, T4 any] struct {
	f1 Field[T1]
	f2 Field[T2]
	f3 Field[T3]
	f4 Field[T4]
}

// Row4 builds a 4-column SQL row value tuple "(f1, f2, f3, f4)".
func Row4[T1, T2, T3, T4 any](f1 Field[T1], f2 Field[T2], f3 Field[T3], f4 Field[T4]) RowTuple4[T1, T2, T3, T4] {
	return RowTuple4[T1, T2, T3, T4]{f1: f1, f2: f2, f3: f3, f4: f4}
}

func (r RowTuple4[T1, T2, T3, T4]) fields() []node { return []node{r.f1, r.f2, r.f3, r.f4} }

func (r RowTuple4[T1, T2, T3, T4]) EQ(v1 T1, v2 T2, v3 T3, v4 T4) Condition {
	return makeTupleCmp(r.fields(), "=", []any{v1, v2, v3, v4})
}
func (r RowTuple4[T1, T2, T3, T4]) NE(v1 T1, v2 T2, v3 T3, v4 T4) Condition {
	return makeTupleCmp(r.fields(), "<>", []any{v1, v2, v3, v4})
}
func (r RowTuple4[T1, T2, T3, T4]) GT(v1 T1, v2 T2, v3 T3, v4 T4) Condition {
	return makeTupleCmp(r.fields(), ">", []any{v1, v2, v3, v4})
}
func (r RowTuple4[T1, T2, T3, T4]) GE(v1 T1, v2 T2, v3 T3, v4 T4) Condition {
	return makeTupleCmp(r.fields(), ">=", []any{v1, v2, v3, v4})
}
func (r RowTuple4[T1, T2, T3, T4]) LT(v1 T1, v2 T2, v3 T3, v4 T4) Condition {
	return makeTupleCmp(r.fields(), "<", []any{v1, v2, v3, v4})
}
func (r RowTuple4[T1, T2, T3, T4]) LE(v1 T1, v2 T2, v3 T3, v4 T4) Condition {
	return makeTupleCmp(r.fields(), "<=", []any{v1, v2, v3, v4})
}

func (r RowTuple4[T1, T2, T3, T4]) In(tuples ...Record4[T1, T2, T3, T4]) Condition {
	rows := make([][]any, len(tuples))
	for i, t := range tuples {
		rows[i] = []any{t.V1, t.V2, t.V3, t.V4}
	}
	return makeTupleIn(r.fields(), rows, false)
}

func (r RowTuple4[T1, T2, T3, T4]) NotIn(tuples ...Record4[T1, T2, T3, T4]) Condition {
	rows := make([][]any, len(tuples))
	for i, t := range tuples {
		rows[i] = []any{t.V1, t.V2, t.V3, t.V4}
	}
	return makeTupleIn(r.fields(), rows, true)
}

// OrderTerm is a typed ORDER BY term carrying the column's Go type T so
// OrderBy1..4 can type-check Seek / SeekBefore keyset pagination arguments at
// compile time. OrderTerm[T] satisfies OrderField.
type OrderTerm[T any] struct {
	field Field[T]
	dir   string
	nulls string
}

// Asc creates an ascending typed OrderTerm[T] for f.
func Asc[T any](f Field[T]) OrderTerm[T] {
	return OrderTerm[T]{field: f, dir: "ASC"}
}

// Desc creates a descending typed OrderTerm[T] for f.
func Desc[T any](f Field[T]) OrderTerm[T] {
	return OrderTerm[T]{field: f, dir: "DESC"}
}

func (o OrderTerm[T]) orderTerm() {}

func (o OrderTerm[T]) render(b *builder) {
	if isNilNode(o.field) {
		b.setError(ErrNilOperand)
		return
	}
	o.field.render(b)
	b.writeString(" ")
	b.writeString(o.dir)
	if o.nulls != "" {
		b.writeString(" NULLS ")
		b.writeString(o.nulls)
	}
}

func (o OrderTerm[T]) NullsFirst() OrderField {
	cp := o
	cp.nulls = "FIRST"
	return cp
}

func (o OrderTerm[T]) NullsLast() OrderField {
	cp := o
	cp.nulls = "LAST"
	return cp
}

// WithNullsFirst returns a copy with NULLS FIRST while preserving OrderTerm[T].
func (o OrderTerm[T]) WithNullsFirst() OrderTerm[T] {
	cp := o
	cp.nulls = "FIRST"
	return cp
}

// WithNullsLast returns a copy with NULLS LAST while preserving OrderTerm[T].
func (o OrderTerm[T]) WithNullsLast() OrderTerm[T] {
	cp := o
	cp.nulls = "LAST"
	return cp
}

type seekSpec struct {
	field node
	desc  bool
	val   any
}

func seekCompareOp(desc, backward bool) string {
	if desc != backward {
		return "<"
	}
	return ">"
}

func buildSeekCondition(specs []seekSpec, backward bool) Condition {
	for _, sp := range specs {
		if isNilNode(sp.field) {
			return newCondition(&errNode{err: ErrNilOperand})
		}
	}
	if len(specs) == 1 {
		op := seekCompareOp(specs[0].desc, backward)
		return newCondition(&binaryPredicate{
			left:  specs[0].field,
			op:    op,
			right: bindForField(specs[0].field, specs[0].val),
		})
	}
	uniform := true
	firstDesc := specs[0].desc
	for _, sp := range specs[1:] {
		if sp.desc != firstDesc {
			uniform = false
			break
		}
	}
	if uniform {
		fields := make([]node, len(specs))
		vals := make([]any, len(specs))
		for i, sp := range specs {
			fields[i] = sp.field
			vals[i] = sp.val
		}
		return makeTupleCmp(fields, seekCompareOp(firstDesc, backward), vals)
	}
	// Mixed ASC/DESC directions: exact lexicographic disjunction.
	var disj node
	for i, sp := range specs {
		var branch node
		for j := 0; j < i; j++ {
			eq := newCondition(&binaryPredicate{
				left:  specs[j].field,
				op:    "=",
				right: bindForField(specs[j].field, specs[j].val),
			})
			branch = combineBool(branch, "AND", eq)
		}
		cmp := newCondition(&binaryPredicate{
			left:  sp.field,
			op:    seekCompareOp(sp.desc, backward),
			right: bindForField(sp.field, sp.val),
		})
		branch = combineBool(branch, "AND", cmp)
		disj = combineBool(disj, "OR", newCondition(branch))
	}
	return newCondition(disj)
}

func (s *selectBuilder[R]) applySeek(specs []seekSpec, backward bool) *selectBuilder[R] {
	cp := s.clone()
	cp.stmt.seekCond = combineBool(cp.stmt.seekCond, "AND", buildSeekCondition(specs, backward))
	return cp
}

// SelectSeekStep1..4 allow typed Seek / SeekBefore keyset pagination after
// OrderBy1..4, or skipping directly to LIMIT/OFFSET and execution.

type SelectSeekStep1[R, T1 any] struct {
	SelectLimitStep[R]
	o1 OrderTerm[T1]
}

func (s SelectSeekStep1[R, T1]) Seek(v1 T1) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{{field: s.o1.field, desc: s.o1.dir == "DESC", val: v1}}, false))
}

func (s SelectSeekStep1[R, T1]) SeekBefore(v1 T1) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{{field: s.o1.field, desc: s.o1.dir == "DESC", val: v1}}, true))
}

type SelectSeekStep2[R, T1, T2 any] struct {
	SelectLimitStep[R]
	o1 OrderTerm[T1]
	o2 OrderTerm[T2]
}

func (s SelectSeekStep2[R, T1, T2]) Seek(v1 T1, v2 T2) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{
		{field: s.o1.field, desc: s.o1.dir == "DESC", val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", val: v2},
	}, false))
}

func (s SelectSeekStep2[R, T1, T2]) SeekBefore(v1 T1, v2 T2) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{
		{field: s.o1.field, desc: s.o1.dir == "DESC", val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", val: v2},
	}, true))
}

type SelectSeekStep3[R, T1, T2, T3 any] struct {
	SelectLimitStep[R]
	o1 OrderTerm[T1]
	o2 OrderTerm[T2]
	o3 OrderTerm[T3]
}

func (s SelectSeekStep3[R, T1, T2, T3]) Seek(v1 T1, v2 T2, v3 T3) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{
		{field: s.o1.field, desc: s.o1.dir == "DESC", val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", val: v2},
		{field: s.o3.field, desc: s.o3.dir == "DESC", val: v3},
	}, false))
}

func (s SelectSeekStep3[R, T1, T2, T3]) SeekBefore(v1 T1, v2 T2, v3 T3) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{
		{field: s.o1.field, desc: s.o1.dir == "DESC", val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", val: v2},
		{field: s.o3.field, desc: s.o3.dir == "DESC", val: v3},
	}, true))
}

type SelectSeekStep4[R, T1, T2, T3, T4 any] struct {
	SelectLimitStep[R]
	o1 OrderTerm[T1]
	o2 OrderTerm[T2]
	o3 OrderTerm[T3]
	o4 OrderTerm[T4]
}

func (s SelectSeekStep4[R, T1, T2, T3, T4]) Seek(v1 T1, v2 T2, v3 T3, v4 T4) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{
		{field: s.o1.field, desc: s.o1.dir == "DESC", val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", val: v2},
		{field: s.o3.field, desc: s.o3.dir == "DESC", val: v3},
		{field: s.o4.field, desc: s.o4.dir == "DESC", val: v4},
	}, false))
}

func (s SelectSeekStep4[R, T1, T2, T3, T4]) SeekBefore(v1 T1, v2 T2, v3 T3, v4 T4) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{
		{field: s.o1.field, desc: s.o1.dir == "DESC", val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", val: v2},
		{field: s.o3.field, desc: s.o3.dir == "DESC", val: v3},
		{field: s.o4.field, desc: s.o4.dir == "DESC", val: v4},
	}, true))
}

// OrderBy1 adds one typed ORDER BY term and returns a keyset-seekable step.
func (s SelectOrderByStep[R]) OrderBy1[T1 any](o1 OrderTerm[T1]) SelectSeekStep1[R, T1] {
	return SelectSeekStep1[R, T1]{
		SelectLimitStep: wrapLimit(s.builder().orderBy([]OrderField{o1})),
		o1:              o1,
	}
}

// OrderBy2 adds two typed ORDER BY terms and returns a keyset-seekable step.
func (s SelectOrderByStep[R]) OrderBy2[T1, T2 any](o1 OrderTerm[T1], o2 OrderTerm[T2]) SelectSeekStep2[R, T1, T2] {
	return SelectSeekStep2[R, T1, T2]{
		SelectLimitStep: wrapLimit(s.builder().orderBy([]OrderField{o1, o2})),
		o1:              o1,
		o2:              o2,
	}
}

// OrderBy3 adds three typed ORDER BY terms and returns a keyset-seekable step.
func (s SelectOrderByStep[R]) OrderBy3[T1, T2, T3 any](o1 OrderTerm[T1], o2 OrderTerm[T2], o3 OrderTerm[T3]) SelectSeekStep3[R, T1, T2, T3] {
	return SelectSeekStep3[R, T1, T2, T3]{
		SelectLimitStep: wrapLimit(s.builder().orderBy([]OrderField{o1, o2, o3})),
		o1:              o1,
		o2:              o2,
		o3:              o3,
	}
}

// OrderBy4 adds four typed ORDER BY terms and returns a keyset-seekable step.
func (s SelectOrderByStep[R]) OrderBy4[T1, T2, T3, T4 any](o1 OrderTerm[T1], o2 OrderTerm[T2], o3 OrderTerm[T3], o4 OrderTerm[T4]) SelectSeekStep4[R, T1, T2, T3, T4] {
	return SelectSeekStep4[R, T1, T2, T3, T4]{
		SelectLimitStep: wrapLimit(s.builder().orderBy([]OrderField{o1, o2, o3, o4})),
		o1:              o1,
		o2:              o2,
		o3:              o3,
		o4:              o4,
	}
}

func (s *selectBuilder[R]) limitNode(n node) *selectBuilder[R] {
	cp := s.clone()
	if isNilNode(n) {
		cp.recordErr(ErrNilOperand)
		return cp
	}
	if cp.setOp != nil {
		cp.setOp.limit = nil
		cp.setOp.limitNode = n
		return cp
	}
	cp.stmt.limit = nil
	cp.stmt.limitNode = n
	return cp
}

func (s *selectBuilder[R]) offsetNode(n node) *selectBuilder[R] {
	cp := s.clone()
	if isNilNode(n) {
		cp.recordErr(ErrNilOperand)
		return cp
	}
	if cp.setOp != nil {
		cp.setOp.offset = nil
		cp.setOp.offsetNode = n
		return cp
	}
	cp.stmt.offset = nil
	cp.stmt.offsetNode = n
	return cp
}

func (s *selectBuilder[R]) withTies() *selectBuilder[R] {
	cp := s.clone()
	if cp.setOp != nil {
		cp.setOp.withTies = true
		return cp
	}
	cp.stmt.withTies = true
	return cp
}

// LimitParam sets LIMIT as a bound parameter ("LIMIT $1" / "LIMIT ?").
func (s SelectLimitStep[R]) LimitParam(n int64) SelectLimitStep[R] {
	return wrapLimit(s.builder().limitNode(bindOf(n)))
}

// OffsetParam sets OFFSET as a bound parameter ("OFFSET $1" / "OFFSET ?").
func (s SelectLimitStep[R]) OffsetParam(n int64) SelectLimitStep[R] {
	return wrapLimit(s.builder().offsetNode(bindOf(n)))
}

// LimitField sets LIMIT to an integer SQL expression.
func (s SelectLimitStep[R]) LimitField(f Field[int64]) SelectLimitStep[R] {
	return wrapLimit(s.builder().limitNode(f))
}

// WithTies switches PostgreSQL pagination to "FETCH FIRST n ROWS WITH TIES".
// Requires a LIMIT; on SQLite returns ErrWithTiesUnsupported.
func (s SelectLimitStep[R]) WithTies() SelectLimitStep[R] {
	return wrapLimit(s.builder().withTies())
}

// LimitParam sets LIMIT as a bound parameter on a compound set operation.
func (s SelectSetOpLimitStep[R]) LimitParam(n int64) SelectSetOpLimitStep[R] {
	return wrapSetOpLimit(s.builder().limitNode(bindOf(n)))
}

// OffsetParam sets OFFSET as a bound parameter on a compound set operation.
func (s SelectSetOpLimitStep[R]) OffsetParam(n int64) SelectSetOpLimitStep[R] {
	return wrapSetOpLimit(s.builder().offsetNode(bindOf(n)))
}

// LimitField sets LIMIT to an integer SQL expression on a compound set operation.
func (s SelectSetOpLimitStep[R]) LimitField(f Field[int64]) SelectSetOpLimitStep[R] {
	return wrapSetOpLimit(s.builder().limitNode(f))
}

// WithTies switches PostgreSQL compound pagination to "FETCH FIRST n ROWS WITH TIES".
func (s SelectSetOpLimitStep[R]) WithTies() SelectSetOpLimitStep[R] {
	return wrapSetOpLimit(s.builder().withTies())
}

func renderWithTies(b *builder, limit *int64, limitNode node, offset *int64, offsetNode node) {
	if b.dialect.Name() == "sqlite" {
		b.setError(ErrWithTiesUnsupported)
		return
	}
	if limit == nil && limitNode == nil {
		b.setError(ErrWithTiesRequiresLimit)
		return
	}
	if offset != nil {
		b.writeString(" OFFSET ")
		b.writeString(strconv.FormatInt(*offset, 10))
		b.writeString(" ROWS")
	} else if offsetNode != nil {
		b.writeString(" OFFSET (")
		offsetNode.render(b)
		b.writeString(") ROWS")
	}
	b.writeString(" FETCH FIRST ")
	if limit != nil {
		b.writeString(strconv.FormatInt(*limit, 10))
	} else {
		b.writeString("(")
		limitNode.render(b)
		b.writeString(")")
	}
	b.writeString(" ROWS WITH TIES")
}

func renderPagination(b *builder, limit *int64, limitNode node, offset *int64, offsetNode node, withTies bool) {
	if withTies {
		renderWithTies(b, limit, limitNode, offset, offsetNode)
		return
	}
	if limitNode == nil && offsetNode == nil {
		b.dialect.renderLimit(b, limit, offset)
		return
	}
	if limit != nil {
		b.writeString(" LIMIT ")
		b.writeString(strconv.FormatInt(*limit, 10))
	} else if limitNode != nil {
		b.writeString(" LIMIT ")
		limitNode.render(b)
	} else if (offset != nil || offsetNode != nil) && b.dialect.Name() == "sqlite" {
		b.writeString(" LIMIT -1")
	}
	if offset != nil {
		b.writeString(" OFFSET ")
		b.writeString(strconv.FormatInt(*offset, 10))
	} else if offsetNode != nil {
		b.writeString(" OFFSET ")
		offsetNode.render(b)
	}
}
