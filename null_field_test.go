package gooq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestNullField_SelectReturningAndColumnsInference(t *testing.T) {
	tbl := NewTable("articles")
	id := NewNumericField[int64](tbl, "id")
	title := NewStringField(tbl, "title")
	subtitle := NewNullStringField(tbl, "subtitle")
	views := NewNullNumericField[int64](tbl, "views")
	publishedAt := NewNullTemporalField(tbl, "published_at")
	meta := NewNullJSONField(tbl, "meta")
	tag := NewNullField[string](tbl, "tag")

	// Select2 infers Record2[int64, sql.Null[string]].
	q2 := Select2(id, subtitle).From(tbl)
	var _ SelectJoinStep[Record2[int64, sql.Null[string]]] = q2
	sqlStr, _, err := q2.SQL()
	if err != nil {
		t.Fatalf("Select2 SQL error: %v", err)
	}
	if sqlStr != `SELECT "articles"."id", "articles"."subtitle" FROM "articles"` {
		t.Fatalf("unexpected Select2 SQL: %s", sqlStr)
	}

	// Select6 infers mixed non-null and null columns.
	q6 := Select6(id, title, subtitle, views, publishedAt, meta).From(tbl)
	var _ SelectJoinStep[Record6[int64, string, sql.Null[string], sql.Null[int64], sql.Null[time.Time], sql.Null[json.RawMessage]]] = q6
	if _, _, err := q6.SQL(); err != nil {
		t.Fatalf("Select6 SQL error: %v", err)
	}

	// Columns2 accepts Field + NullField and infers sql.Null[T] for Values.
	ins := InsertInto(tbl).
		Columns2(title, subtitle).
		Values("Hello", sql.Null[string]{V: "World", Valid: true}).
		Values("Bare", sql.Null[string]{}).
		Returning2(id, subtitle)
	var _ ReturningStep[Record2[int64, sql.Null[string]]] = ins
	insSQL, insArgs, err := ins.SQL()
	if err != nil {
		t.Fatalf("Insert SQL error: %v", err)
	}
	wantIns := `INSERT INTO "articles" ("title", "subtitle") VALUES ($1, $2), ($3, $4) RETURNING "id", "subtitle"`
	if insSQL != wantIns {
		t.Fatalf("Insert SQL:\n got: %s\nwant: %s", insSQL, wantIns)
	}
	if len(insArgs) != 4 {
		t.Fatalf("expected 4 args, got %d", len(insArgs))
	}

	// NullJSONField bind normalization in Columns1.Values.
	insJSON := InsertInto(tbl).
		Columns1(meta).
		Values(sql.Null[json.RawMessage]{V: json.RawMessage(`{"k":1}`), Valid: true}).
		Values(sql.Null[json.RawMessage]{})
	_, jArgs, err := insJSON.SQL()
	if err != nil {
		t.Fatalf("Insert JSON SQL error: %v", err)
	}
	if string(jArgs[0].([]byte)) != `{"k":1}` || jArgs[1] != nil {
		t.Fatalf("unexpected JSON args: %#v", jArgs)
	}

	// Update/Delete Returning with NullField.
	upd := Update(tbl).Set(subtitle.SetValue(sql.Null[string]{})).Where(id.EQ(1)).Returning1(tag)
	var _ ReturningStep[Record1[sql.Null[string]]] = upd
	if s, _, err := upd.SQL(); err != nil || s != `UPDATE "articles" SET "subtitle" = NULL WHERE "articles"."id" = $1 RETURNING "tag"` {
		t.Fatalf("unexpected Update SQL: %s, err=%v", s, err)
	}

	del := DeleteFrom(tbl).Where(tag.IsNull()).Returning1(subtitle)
	var _ ReturningStep[Record1[sql.Null[string]]] = del
	if _, _, err := del.SQL(); err != nil {
		t.Fatalf("Delete SQL error: %v", err)
	}
}

func TestNullField_PredicatesAssignmentsAndCoalesce(t *testing.T) {
	tbl := NewTable("articles")
	other := NewTable("other")
	title := NewStringField(tbl, "title")
	subtitle := NewNullStringField(tbl, "subtitle")
	otherSub := NewNullStringField(other, "subtitle")
	subQ := Select1(title).From(tbl)

	conds := []Condition{
		subtitle.EQ("a"),
		subtitle.NE("b"),
		subtitle.GT("a"),
		subtitle.LT("z"),
		subtitle.GE("a"),
		subtitle.LE("z"),
		subtitle.In("a", "b"),
		subtitle.NotIn("c"),
		subtitle.InSubquery(subQ),
		subtitle.NotInSubquery(subQ),
		subtitle.InTypedSubquery(subQ),
		subtitle.NotInTypedSubquery(subQ),
		subtitle.IsNull(),
		subtitle.IsNotNull(),
		subtitle.IsDistinctFrom("x"),
		subtitle.IsNotDistinctFrom("y"),
		subtitle.IsDistinctFromField(title),
		subtitle.IsNotDistinctFromField(title),
		subtitle.IsDistinctFromNullField(otherSub),
		subtitle.IsNotDistinctFromNullField(otherSub),
		subtitle.Between("a", "z"),
		subtitle.NotBetween("a", "z"),
		subtitle.BetweenField(title, title),
		subtitle.NotBetweenField(title, title),
		subtitle.EQField(title),
		subtitle.NEField(title),
		subtitle.GTField(title),
		subtitle.LTField(title),
		subtitle.GEField(title),
		subtitle.LEField(title),
		subtitle.EQNullField(otherSub),
		subtitle.NENullField(otherSub),
		subtitle.GTNullField(otherSub),
		subtitle.LTNullField(otherSub),
		subtitle.GENullField(otherSub),
		subtitle.LENullField(otherSub),
	}
	for i, c := range conds {
		if _, _, err := Select1(title).From(tbl).Where(c).SQL(); err != nil {
			t.Fatalf("cond[%d] failed: %v", i, err)
		}
	}

	// Nil operand guards.
	nilConds := []Condition{
		subtitle.EQField(nil),
		subtitle.EQNullField(nil),
		subtitle.BetweenField(nil, title),
		subtitle.NotBetweenField(title, nil),
	}
	for i, c := range nilConds {
		if _, _, err := Select1(title).From(tbl).Where(c).SQL(); !errors.Is(err, ErrNilOperand) {
			t.Fatalf("nilCond[%d]: expected ErrNilOperand, got %v", i, err)
		}
	}

	// Coalesce lifts NullField[T] -> Field[T].
	var nonNull Field[string] = subtitle.Coalesce("untitled")
	if s, args, err := Select1(nonNull).From(tbl).SQL(); err != nil || s != `SELECT COALESCE("articles"."subtitle", $1) FROM "articles"` || args[0] != "untitled" {
		t.Fatalf("Coalesce: sql=%s args=%v err=%v", s, args, err)
	}
	var nonNullField Field[string] = subtitle.CoalesceField(title)
	if s, _, err := Select1(nonNullField).From(tbl).SQL(); err != nil || s != `SELECT COALESCE("articles"."subtitle", "articles"."title") FROM "articles"` {
		t.Fatalf("CoalesceField: sql=%s err=%v", s, err)
	}
	if _, _, err := Select1(subtitle.CoalesceField(nil)).From(tbl).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("CoalesceField(nil): expected ErrNilOperand, got %v", err)
	}

	// Assignments and ordering.
	upd := Update(tbl).
		Set(subtitle.Set("ok")).
		Set(subtitle.SetValue(sql.Null[string]{V: "val", Valid: true})).
		Set(subtitle.SetField(title)).
		Set(subtitle.SetNullField(otherSub)).
		Set(subtitle.SetNull()).
		Set(subtitle.SetDefault()).
		Set(subtitle.SetSubquery(subQ))
	if _, _, err := upd.SQL(); err != nil {
		t.Fatalf("Update assignments error: %v", err)
	}
	for _, a := range []Assignment{subtitle.SetField(nil), subtitle.SetNullField(nil), subtitle.SetSubquery(nil)} {
		if _, _, err := Update(tbl).Set(a).SQL(); !errors.Is(err, ErrNilOperand) {
			t.Fatalf("expected ErrNilOperand on nil assignment, got %v", err)
		}
	}

	// Ordering & aliasing.
	if _, _, err := Select1(subtitle.As("sub")).From(tbl).OrderBy(subtitle.Asc(), subtitle.Desc()).SQL(); err != nil {
		t.Fatalf("order/alias error: %v", err)
	}

	// Nullable helper.
	lifted := Nullable(title)
	var _ NullField[string] = lifted
	if s, _, err := Select1(lifted).From(tbl).SQL(); err != nil || s != `SELECT "articles"."title" FROM "articles"` {
		t.Fatalf("Nullable SQL=%s err=%v", s, err)
	}
	if _, _, err := Select1(Nullable[string](nil)).From(tbl).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("Nullable(nil): expected ErrNilOperand, got %v", err)
	}
}

func TestNullRefinedFields_StringNumericTemporalJSON(t *testing.T) {
	tbl := NewTable("items")
	s := NewNullStringField(tbl, "name")
	n := NewNullNumericField[int64](tbl, "score")
	nonNullN := NewNumericField[int64](tbl, "base")
	tm := NewNullTemporalField(tbl, "created_at")
	js := NewNullJSONField(tbl, "payload")

	// NullStringField
	var _ NullStringField = s.Concat("!").Substring(1, 3).SubstringFrom(2).Replace("a", "b").AliasAs("n")
	var _ NullNumericField[int64] = s.Position("x")
	var _ StringField = s.CoalesceString("none")
	for _, c := range []Condition{s.Like("a%"), s.NotLike("b%"), s.ILike("c%"), s.Contains("x"), s.StartsWith("y"), s.EndsWith("z")} {
		if _, _, err := Select1(s).From(tbl).Where(c).SQL(); err != nil {
			t.Fatalf("NullStringField predicate err: %v", err)
		}
	}
	if _, _, err := Select3(s.Concat("!").Substring(1, 2).SubstringFrom(1).Replace("a", "b").AliasAs("s"), s.Position("x"), s.CoalesceString("d")).From(tbl).SQL(); err != nil {
		t.Fatalf("NullStringField expr err: %v", err)
	}

	// NullNumericField
	var _ NullNumericField[int64] = n.Add(1).Sub(2).Mul(3).Div(4).ModVal(5).AddField(nonNullN).SubField(nonNullN).MulField(nonNullN).DivField(nonNullN).ModField(nonNullN).AddNullField(n).SubNullField(n).MulNullField(n).DivNullField(n).ModNullField(n).Neg().AliasAs("num")
	var _ NumericField[int64] = n.CoalesceNumeric(0)
	if _, _, err := Select2(n.Add(1).Neg().AliasAs("x"), n.CoalesceNumeric(0)).From(tbl).SQL(); err != nil {
		t.Fatalf("NullNumericField err: %v", err)
	}
	if _, _, err := Select1(n.AddField(nil)).From(tbl).SQL(); !errors.Is(err, ErrNilOperand) {
		t.Fatalf("NullNumericField nil guard err: %v", err)
	}

	// NullTemporalField
	var _ NullNumericField[int64] = tm.Year()
	var _ NullTemporalField = tm.AddYears(1).AddMonths(2).AddDays(3).AddHours(4).AddMinutes(5).AddSeconds(6).AliasAs("t")
	var _ TemporalField = tm.CoalesceTemporal(time.Unix(0, 0).UTC())
	if _, _, err := Select6(tm.Year(), tm.Month(), tm.Day(), tm.Hour(), tm.Minute(), tm.Second()).From(tbl).SQL(); err != nil {
		t.Fatalf("NullTemporalField extract err: %v", err)
	}
	if _, _, err := Select2(tm.AddDays(1).AliasAs("next"), tm.CoalesceTemporal(time.Unix(0, 0).UTC())).From(tbl).SQL(); err != nil {
		t.Fatalf("NullTemporalField add err: %v", err)
	}

	// NullJSONField
	var _ NullJSONField = js.GetAttribute("a").GetElement(0).AliasAs("j")
	var _ NullStringField = js.GetAttributeAsText("a")
	var _ NullStringField = js.GetElementAsText(0)
	var _ JSONField = js.CoalesceJSON(json.RawMessage(`{}`))
	if _, _, err := Select4(js.GetAttribute("a"), js.GetAttributeAsText("b"), js.GetElement(0), js.GetElementAsText(1)).From(tbl).SQL(); err != nil {
		t.Fatalf("NullJSONField err: %v", err)
	}
	if _, _, err := Select1(js.CoalesceJSON(json.RawMessage(`{}`))).From(tbl).SQL(); err != nil {
		t.Fatalf("NullJSONField coalesce err: %v", err)
	}
}

func TestNullField_ScanAndDynamicRecordField(t *testing.T) {
	tbl := NewTable("articles")
	title := NewStringField(tbl, "title")
	subtitle := NewNullStringField(tbl, "subtitle")
	views := NewNullNumericField[int64](tbl, "views")

	resetFake()
	db := openFakeDB()
	defer db.Close()

	queueRows([]string{"title", "subtitle", "views"},
		[]driver.Value{"Go 1.27", "Generic Methods", int64(42)},
		[]driver.Value{"Empty", nil, nil},
	)

	rows, err := Select3(title, subtitle, views).From(tbl).Fetch(context.Background(), db)
	if err != nil {
		t.Fatalf("Fetch error: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0].V1 != "Go 1.27" || !rows[0].V2.Valid || rows[0].V2.V != "Generic Methods" || !rows[0].V3.Valid || rows[0].V3.V != 42 {
		t.Fatalf("unexpected row 0: %+v", rows[0])
	}
	if rows[1].V1 != "Empty" || rows[1].V2.Valid || rows[1].V3.Valid {
		t.Fatalf("unexpected row 1: %+v", rows[1])
	}

	// Dynamic Select + Record.Field with NullField.
	queueRows([]string{"title", "subtitle", "views"},
		[]driver.Value{"Go 1.27", "Generic Methods", int64(42)},
		[]driver.Value{"Empty", nil, nil},
	)
	dynRows, err := Select(title, subtitle, views).From(tbl).Fetch(context.Background(), db)
	if err != nil {
		t.Fatalf("Dynamic Fetch error: %v", err)
	}
	gotSub0, err := dynRows[0].Field(subtitle)
	if err != nil || !gotSub0.Valid || gotSub0.V != "Generic Methods" {
		t.Fatalf("dynRows[0].Field(subtitle) = (%+v, %v)", gotSub0, err)
	}
	gotSub1, err := dynRows[1].Field(subtitle)
	if err != nil || gotSub1.Valid {
		t.Fatalf("dynRows[1].Field(subtitle) = (%+v, %v)", gotSub1, err)
	}

	// Raw Record (e.g. from SELECT *) converting raw value to sql.Null[string].
	rawRec := Record{columns: []string{"subtitle"}, values: []any{"raw-val"}}
	gotRaw, err := rawRec.Field(subtitle)
	if err != nil || !gotRaw.Valid || gotRaw.V != "raw-val" {
		t.Fatalf("rawRec.Field(subtitle) = (%+v, %v)", gotRaw, err)
	}
}
