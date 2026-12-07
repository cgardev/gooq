package gooq

import (
	"database/sql/driver"
	"reflect"
	"strconv"
	"strings"
)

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
	if fb := findFieldBinder(f); fb != nil {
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

func (r RowTuple3[T1, T2, T3]) EQRow(o RowTuple3[T1, T2, T3]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "=")
}
func (r RowTuple3[T1, T2, T3]) NERow(o RowTuple3[T1, T2, T3]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "<>")
}
func (r RowTuple3[T1, T2, T3]) GTRow(o RowTuple3[T1, T2, T3]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), ">")
}
func (r RowTuple3[T1, T2, T3]) GERow(o RowTuple3[T1, T2, T3]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), ">=")
}
func (r RowTuple3[T1, T2, T3]) LTRow(o RowTuple3[T1, T2, T3]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "<")
}
func (r RowTuple3[T1, T2, T3]) LERow(o RowTuple3[T1, T2, T3]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "<=")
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

func (r RowTuple4[T1, T2, T3, T4]) EQRow(o RowTuple4[T1, T2, T3, T4]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "=")
}
func (r RowTuple4[T1, T2, T3, T4]) NERow(o RowTuple4[T1, T2, T3, T4]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "<>")
}
func (r RowTuple4[T1, T2, T3, T4]) GTRow(o RowTuple4[T1, T2, T3, T4]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), ">")
}
func (r RowTuple4[T1, T2, T3, T4]) GERow(o RowTuple4[T1, T2, T3, T4]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), ">=")
}
func (r RowTuple4[T1, T2, T3, T4]) LTRow(o RowTuple4[T1, T2, T3, T4]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "<")
}
func (r RowTuple4[T1, T2, T3, T4]) LERow(o RowTuple4[T1, T2, T3, T4]) Condition {
	return makeTupleFieldCmp(r.fields(), o.fields(), "<=")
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
	nulls string // "", "FIRST", or "LAST"
	val   any
}

type seekClause struct {
	specs    []seekSpec
	backward bool
}

func isSQLNullValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Ptr && rv.IsNil() {
		return true
	}
	if dv, ok := v.(driver.Valuer); ok {
		val, err := dv.Value()
		return err == nil && val == nil
	}
	return false
}

func seekEffectiveNulls(nulls string, backward bool) string {
	if !backward || nulls == "" {
		return nulls
	}
	if nulls == "FIRST" {
		return "LAST"
	}
	return "FIRST"
}

func seekCompareOp(desc, backward bool) string {
	if desc != backward {
		return "<"
	}
	return ">"
}

// seekNullCursorNode handles a NULL seek cursor when NULLS FIRST/LAST was not
// specified explicitly, using the active dialect's default NULL ordering
// (PostgreSQL: ASC=LAST, DESC=FIRST; SQLite: ASC=FIRST, DESC=LAST).
type seekNullCursorNode struct {
	field node
	desc  bool
}

func (n *seekNullCursorNode) render(b *builder) {
	nullsFirst := n.desc
	if b.dialect.Name() == "sqlite" {
		nullsFirst = !n.desc
	}
	if nullsFirst {
		n.field.render(b)
		b.writeString(" IS NOT NULL")
		return
	}
	b.writeString("1 = 0")
}

func seekTermEq(sp seekSpec) Condition {
	if isSQLNullValue(sp.val) {
		return newCondition(&nullPredicate{operand: sp.field})
	}
	return newCondition(&binaryPredicate{
		left:  sp.field,
		op:    "=",
		right: bindForField(sp.field, sp.val),
	})
}

func seekTermAfter(sp seekSpec, backward bool) Condition {
	effDesc := sp.desc != backward
	effNulls := seekEffectiveNulls(sp.nulls, backward)
	if isSQLNullValue(sp.val) {
		switch effNulls {
		case "FIRST":
			return newCondition(&nullPredicate{operand: sp.field, negated: true})
		case "LAST":
			return False()
		default:
			return newCondition(&seekNullCursorNode{field: sp.field, desc: effDesc})
		}
	}
	cmp := newCondition(&binaryPredicate{
		left:  sp.field,
		op:    seekCompareOp(sp.desc, backward),
		right: bindForField(sp.field, sp.val),
	})
	if effNulls == "LAST" {
		return Or(cmp, newCondition(&nullPredicate{operand: sp.field}))
	}
	return cmp
}

func canUseUniformTupleSeek(specs []seekSpec) bool {
	if len(specs) <= 1 {
		return false
	}
	firstDesc := specs[0].desc
	for _, sp := range specs {
		if sp.desc != firstDesc || sp.nulls != "" || isSQLNullValue(sp.val) {
			return false
		}
	}
	return true
}

func buildSeekCondition(specs []seekSpec, backward bool) Condition {
	for _, sp := range specs {
		if isNilNode(sp.field) {
			return newCondition(&errNode{err: ErrNilOperand})
		}
	}
	if len(specs) == 1 {
		return seekTermAfter(specs[0], backward)
	}
	if canUseUniformTupleSeek(specs) {
		fields := make([]node, len(specs))
		vals := make([]any, len(specs))
		for i, sp := range specs {
			fields[i] = sp.field
			vals[i] = sp.val
		}
		return makeTupleCmp(fields, seekCompareOp(specs[0].desc, backward), vals)
	}
	// Mixed ASC/DESC or NULL-aware keyset: exact lexicographic disjunction.
	var disj node
	for i, sp := range specs {
		var branch node
		for j := 0; j < i; j++ {
			branch = combineBool(branch, "AND", seekTermEq(specs[j]))
		}
		branch = combineBool(branch, "AND", seekTermAfter(sp, backward))
		disj = combineBool(disj, "OR", newCondition(branch))
	}
	return newCondition(disj)
}

func combineSeekClauses(acc node, seeks []seekClause) node {
	for _, sc := range seeks {
		acc = combineBool(acc, "AND", buildSeekCondition(sc.specs, sc.backward))
	}
	return acc
}

func isAggregateFuncName(name string) bool {
	switch strings.ToUpper(name) {
	case "COUNT", "SUM", "AVG", "MIN", "MAX", "STRING_AGG", "ARRAY_AGG", "GROUP_CONCAT":
		return true
	default:
		return false
	}
}

func funcNodeContainsAggregate(fn *funcNode) bool {
	if isAggregateFuncName(fn.name) {
		return true
	}
	for _, a := range fn.args {
		if nodeContainsAggregate(a) {
			return true
		}
	}
	return false
}

func nodeContainsAggregate(n node) bool {
	if isNilNode(n) {
		return false
	}
	switch x := unwrapAllExpr(n).(type) {
	case *aggNode:
		return true
	case *funcNode:
		return funcNodeContainsAggregate(x)
	case *aliasNode:
		return nodeContainsAggregate(x.inner)
	default:
		return false
	}
}

func (s *selectStmt) seekBelongsInHaving() bool {
	if len(s.seeks) == 0 {
		return false
	}
	if len(s.groupBy) > 0 || s.having != nil {
		return true
	}
	for _, sc := range s.seeks {
		for _, sp := range sc.specs {
			if nodeContainsAggregate(sp.field) {
				return true
			}
		}
	}
	return false
}

func projectionOutputName(item node, idx int) (string, bool) {
	if isNilNode(item) {
		return "", false
	}
	if _, isStar := unwrapAllExpr(item).(*starNode); isStar {
		return "*", true
	}
	if an := outermostAliasNode(item); an != nil && an.alias != "" {
		return an.alias, false
	}
	if af, ok := item.(AnyField); ok && af.Name() != "" {
		return af.Name(), false
	}
	return "__c" + strconv.Itoa(idx), false
}

const distinctOnDerivedAlias = "__gooq_d"

func (s *selectStmt) renderDistinctOnOuterSelect(b *builder) bool {
	outNames := make([]string, len(s.projection))
	for i, item := range s.projection {
		name, isStar := projectionOutputName(item, i)
		if isStar {
			b.setError(ErrDistinctOnUnsupported)
			return false
		}
		outNames[i] = name
	}
	b.writeString("SELECT ")
	for i, name := range outNames {
		if i > 0 {
			b.writeString(", ")
		}
		b.writeIdentifier(distinctOnDerivedAlias, "__c"+strconv.Itoa(i))
		b.writeString(" AS ")
		b.writeIdentifier(name)
	}
	return true
}

func (s *selectStmt) renderDistinctOnInnerProjections(b *builder) ([]seekClause, bool) {
	b.writeString(" FROM (SELECT DISTINCT ON (")
	renderList(b, s.distinctOn)
	b.writeString(") ")
	for i, item := range s.projection {
		if i > 0 {
			b.writeString(", ")
		}
		if an := outermostAliasNode(item); an != nil {
			an.inner.render(b)
		} else {
			item.render(b)
		}
		b.writeString(" AS ")
		b.writeIdentifier("__c" + strconv.Itoa(i))
	}
	outerSeeks := make([]seekClause, len(s.seeks))
	for ci, sc := range s.seeks {
		outerSpecs := make([]seekSpec, len(sc.specs))
		for si, sp := range sc.specs {
			if isNilNode(sp.field) {
				b.setError(ErrNilOperand)
				return nil, false
			}
			skName := "__sk_" + strconv.Itoa(ci) + "_" + strconv.Itoa(si)
			b.writeString(", ")
			sp.field.render(b)
			b.writeString(" AS ")
			b.writeIdentifier(skName)
			col := node(&columnNode{qualifier: distinctOnDerivedAlias, name: skName, aliased: true})
			if fb := findFieldBinder(sp.field); fb != nil {
				col = &scannedNode{inner: col, binder: fb}
			}
			outerSpecs[si] = seekSpec{field: col, desc: sp.desc, nulls: sp.nulls, val: sp.val}
		}
		outerSeeks[ci] = seekClause{specs: outerSpecs, backward: sc.backward}
	}
	return outerSeeks, true
}

func renderOuterSeekOrderBy(b *builder, outerSeeks []seekClause) {
	if len(outerSeeks) == 0 || len(outerSeeks[0].specs) == 0 {
		return
	}
	b.writeString(" ORDER BY ")
	for i, sp := range outerSeeks[0].specs {
		if i > 0 {
			b.writeString(", ")
		}
		sp.field.render(b)
		if sp.desc {
			b.writeString(" DESC")
		} else {
			b.writeString(" ASC")
		}
		if sp.nulls != "" {
			b.writeString(" NULLS ")
			b.writeString(sp.nulls)
		}
	}
}

func (s *selectStmt) renderDistinctOnSeek(b *builder) {
	if b.dialect.Name() == "sqlite" {
		b.setError(ErrDistinctOnUnsupported)
		return
	}
	if s.with != nil {
		s.with.render(b)
	}
	if !s.renderDistinctOnOuterSelect(b) {
		return
	}
	outerSeeks, ok := s.renderDistinctOnInnerProjections(b)
	if !ok {
		return
	}

	whereSemi := renderFromAndJoins(b, s.from, s.joins)
	var innerWhere node
	for _, sa := range whereSemi {
		innerWhere = combineBool(innerWhere, "AND", newCondition(sa))
	}
	if s.where != nil {
		innerWhere = combineBool(innerWhere, "AND", newCondition(s.where))
	}
	if innerWhere != nil {
		b.writeString(" WHERE ")
		innerWhere.render(b)
	}
	if len(s.groupBy) > 0 {
		b.writeString(" GROUP BY ")
		renderList(b, s.groupBy)
	}
	if s.having != nil {
		b.writeString(" HAVING ")
		s.having.render(b)
	}
	if len(s.orderBy) > 0 {
		b.writeString(" ORDER BY ")
		renderList(b, s.orderBy)
	}
	b.writeString(") AS ")
	b.writeIdentifier(distinctOnDerivedAlias)

	if outerWhere := combineSeekClauses(nil, outerSeeks); outerWhere != nil {
		b.writeString(" WHERE ")
		outerWhere.render(b)
	}
	renderOuterSeekOrderBy(b, outerSeeks)
	renderPagination(b, s.limit, s.limitNode, s.offset, s.offsetNode, s.withTies, len(s.orderBy) > 0)
	b.dialect.renderLock(b, s.lockMode, s.skipLocked)
}

func (s *selectBuilder[R]) applySeek(specs []seekSpec, backward bool) *selectBuilder[R] {
	cp := s.clone()
	cp.stmt.seeks = append(cp.stmt.seeks, seekClause{specs: specs, backward: backward})
	return cp
}

// SelectSeekStep1..4 allow typed Seek / SeekBefore keyset pagination after
// OrderBy1..4, or skipping directly to LIMIT/OFFSET and execution.

type SelectSeekStep1[R, T1 any] struct {
	SelectLimitStep[R]
	o1 OrderTerm[T1]
}

func (s SelectSeekStep1[R, T1]) Seek(v1 T1) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{{field: s.o1.field, desc: s.o1.dir == "DESC", nulls: s.o1.nulls, val: v1}}, false))
}

func (s SelectSeekStep1[R, T1]) SeekBefore(v1 T1) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{{field: s.o1.field, desc: s.o1.dir == "DESC", nulls: s.o1.nulls, val: v1}}, true))
}

type SelectSeekStep2[R, T1, T2 any] struct {
	SelectLimitStep[R]
	o1 OrderTerm[T1]
	o2 OrderTerm[T2]
}

func (s SelectSeekStep2[R, T1, T2]) Seek(v1 T1, v2 T2) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{
		{field: s.o1.field, desc: s.o1.dir == "DESC", nulls: s.o1.nulls, val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", nulls: s.o2.nulls, val: v2},
	}, false))
}

func (s SelectSeekStep2[R, T1, T2]) SeekBefore(v1 T1, v2 T2) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{
		{field: s.o1.field, desc: s.o1.dir == "DESC", nulls: s.o1.nulls, val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", nulls: s.o2.nulls, val: v2},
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
		{field: s.o1.field, desc: s.o1.dir == "DESC", nulls: s.o1.nulls, val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", nulls: s.o2.nulls, val: v2},
		{field: s.o3.field, desc: s.o3.dir == "DESC", nulls: s.o3.nulls, val: v3},
	}, false))
}

func (s SelectSeekStep3[R, T1, T2, T3]) SeekBefore(v1 T1, v2 T2, v3 T3) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{
		{field: s.o1.field, desc: s.o1.dir == "DESC", nulls: s.o1.nulls, val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", nulls: s.o2.nulls, val: v2},
		{field: s.o3.field, desc: s.o3.dir == "DESC", nulls: s.o3.nulls, val: v3},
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
		{field: s.o1.field, desc: s.o1.dir == "DESC", nulls: s.o1.nulls, val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", nulls: s.o2.nulls, val: v2},
		{field: s.o3.field, desc: s.o3.dir == "DESC", nulls: s.o3.nulls, val: v3},
		{field: s.o4.field, desc: s.o4.dir == "DESC", nulls: s.o4.nulls, val: v4},
	}, false))
}

func (s SelectSeekStep4[R, T1, T2, T3, T4]) SeekBefore(v1 T1, v2 T2, v3 T3, v4 T4) SelectLimitStep[R] {
	return wrapLimit(s.builder().applySeek([]seekSpec{
		{field: s.o1.field, desc: s.o1.dir == "DESC", nulls: s.o1.nulls, val: v1},
		{field: s.o2.field, desc: s.o2.dir == "DESC", nulls: s.o2.nulls, val: v2},
		{field: s.o3.field, desc: s.o3.dir == "DESC", nulls: s.o3.nulls, val: v3},
		{field: s.o4.field, desc: s.o4.dir == "DESC", nulls: s.o4.nulls, val: v4},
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

func renderWithTies(b *builder, limit *int64, limitNode node, offset *int64, offsetNode node, hasOrderBy bool) {
	if b.dialect.Name() == "sqlite" {
		b.setError(ErrWithTiesUnsupported)
		return
	}
	if limit == nil && limitNode == nil {
		b.setError(ErrWithTiesRequiresLimit)
		return
	}
	if !hasOrderBy {
		b.setError(ErrWithTiesRequiresOrderBy)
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

func renderPagination(b *builder, limit *int64, limitNode node, offset *int64, offsetNode node, withTies, hasOrderBy bool) {
	if withTies {
		renderWithTies(b, limit, limitNode, offset, offsetNode, hasOrderBy)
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
