package gooq

import (
	"fmt"
	"time"
)

// TemporalField is a Field[time.Time] augmented with date and time operations
// that only make sense for temporal columns: component extraction and calendar
// arithmetic. It is the Go counterpart of jOOQ's temporal field families
// together with the DSL extract and dateAdd functions.
//
// On PostgreSQL the operations render through EXTRACT and MAKE_INTERVAL. On
// SQLite they render through STRFTIME and DATETIME, which operate on the text
// representation of the stored value; the driver must therefore store
// timestamps in a form SQLite's date and time functions understand, such as
// ISO-8601 text (for modernc.org/sqlite, the "_time_format=sqlite" connection
// option).
type TemporalField interface {
	Field[time.Time]

	// Component extraction. Each returns the named calendar or clock component
	// of the value as an integer field: Year the four-digit year, Month 1-12,
	// Day 1-31, Hour 0-23, Minute 0-59, and Second 0-59. Second discards any
	// fractional part on both dialects.
	Year() Field[int64]
	Month() Field[int64]
	Day() Field[int64]
	Hour() Field[int64]
	Minute() Field[int64]
	Second() Field[int64]

	// Calendar arithmetic. Each returns a field shifted by the given number of
	// units; a negative count shifts into the past. On SQLite the result is the
	// text produced by DATETIME ("YYYY-MM-DD HH:MM:SS"), which compares
	// correctly against other DATETIME results but scans as text rather than as
	// a time.Time.
	AddYears(count int) Field[time.Time]
	AddMonths(count int) Field[time.Time]
	AddDays(count int) Field[time.Time]
	AddHours(count int) Field[time.Time]
	AddMinutes(count int) Field[time.Time]
	AddSeconds(count int) Field[time.Time]
}

// temporalField is the concrete TemporalField.
type temporalField struct {
	field[time.Time]
}

// datePart names one temporal component together with its dialect-specific
// spellings: the PostgreSQL EXTRACT keyword and MAKE_INTERVAL parameter, and
// the SQLite STRFTIME directive and DATETIME modifier unit.
type datePart struct {
	pgExtract    string
	pgInterval   string
	sqliteFormat string
	sqliteUnit   string
}

var (
	partYear   = datePart{pgExtract: "YEAR", pgInterval: "years", sqliteFormat: "%Y", sqliteUnit: "years"}
	partMonth  = datePart{pgExtract: "MONTH", pgInterval: "months", sqliteFormat: "%m", sqliteUnit: "months"}
	partDay    = datePart{pgExtract: "DAY", pgInterval: "days", sqliteFormat: "%d", sqliteUnit: "days"}
	partHour   = datePart{pgExtract: "HOUR", pgInterval: "hours", sqliteFormat: "%H", sqliteUnit: "hours"}
	partMinute = datePart{pgExtract: "MINUTE", pgInterval: "mins", sqliteFormat: "%M", sqliteUnit: "minutes"}
	partSecond = datePart{pgExtract: "SECOND", pgInterval: "secs", sqliteFormat: "%S", sqliteUnit: "seconds"}
)

// extractExpr renders the extraction of one temporal component as an integer.
// PostgreSQL renders CAST(EXTRACT(part FROM operand) AS INTEGER); SQLite
// renders CAST(STRFTIME(format, operand) AS INTEGER). For the SECOND part the
// PostgreSQL extraction is wrapped in FLOOR, because EXTRACT(SECOND ...)
// carries a fractional part that CAST would round while SQLite's %S truncates;
// flooring keeps both dialects on the same whole-second value.
type extractExpr struct {
	operand node
	part    datePart
}

func (e *extractExpr) render(b *builder) {
	if b.dialect.Name() == "sqlite" {
		b.writeString("CAST(STRFTIME('")
		b.writeString(e.part.sqliteFormat)
		b.writeString("', ")
		e.operand.render(b)
		b.writeString(") AS INTEGER)")
		return
	}
	if e.part.pgExtract == "SECOND" {
		b.writeString("CAST(FLOOR(EXTRACT(SECOND FROM ")
		e.operand.render(b)
		b.writeString(")) AS INTEGER)")
		return
	}
	b.writeString("CAST(EXTRACT(")
	b.writeString(e.part.pgExtract)
	b.writeString(" FROM ")
	e.operand.render(b)
	b.writeString(") AS INTEGER)")
}

// dateAddExpr renders a temporal value shifted by a whole number of one unit.
// PostgreSQL renders (operand + MAKE_INTERVAL(unit => count)) binding the count
// as an argument; SQLite renders DATETIME(operand, modifier) binding the whole
// modifier string (for example "+3 days") as an argument.
type dateAddExpr struct {
	operand node
	part    datePart
	count   int
}

func (e *dateAddExpr) render(b *builder) {
	if b.dialect.Name() == "sqlite" {
		b.writeString("DATETIME(")
		e.operand.render(b)
		b.writeString(", ")
		b.bind(fmt.Sprintf("%+d %s", e.count, e.part.sqliteUnit))
		b.writeString(")")
		return
	}
	b.writeString("(")
	e.operand.render(b)
	b.writeString(" + MAKE_INTERVAL(")
	b.writeString(e.part.pgInterval)
	b.writeString(" => ")
	// MAKE_INTERVAL declares its unit parameters as integer (secs as double
	// precision); binding an int32 lets the driver declare a type PostgreSQL
	// accepts for either without an explicit cast.
	b.bind(int32(e.count))
	b.writeString("))")
}

func (t temporalField) extract(part datePart) Field[int64] {
	return field[int64]{expr: &extractExpr{operand: t.expr, part: part}, name: t.name}
}

func (t temporalField) Year() Field[int64]   { return t.extract(partYear) }
func (t temporalField) Month() Field[int64]  { return t.extract(partMonth) }
func (t temporalField) Day() Field[int64]    { return t.extract(partDay) }
func (t temporalField) Hour() Field[int64]   { return t.extract(partHour) }
func (t temporalField) Minute() Field[int64] { return t.extract(partMinute) }
func (t temporalField) Second() Field[int64] { return t.extract(partSecond) }

func (t temporalField) add(part datePart, count int) Field[time.Time] {
	return field[time.Time]{expr: &dateAddExpr{operand: t.expr, part: part, count: count}, name: t.name}
}

func (t temporalField) AddYears(count int) Field[time.Time]   { return t.add(partYear, count) }
func (t temporalField) AddMonths(count int) Field[time.Time]  { return t.add(partMonth, count) }
func (t temporalField) AddDays(count int) Field[time.Time]    { return t.add(partDay, count) }
func (t temporalField) AddHours(count int) Field[time.Time]   { return t.add(partHour, count) }
func (t temporalField) AddMinutes(count int) Field[time.Time] { return t.add(partMinute, count) }
func (t temporalField) AddSeconds(count int) Field[time.Time] { return t.add(partSecond, count) }

// NewTemporalField builds a qualified temporal column field.
func NewTemporalField(base TableImpl, name string) TemporalField {
	return temporalField{field: field[time.Time]{expr: &columnNode{qualifier: base.Qualifier(), name: name}, name: name}}
}

// CurrentTimestamp returns the CURRENT_TIMESTAMP standard SQL value: the
// current date and time at the start of the statement or transaction. Both
// PostgreSQL and SQLite support the spelling; on SQLite the value is UTC text
// ("YYYY-MM-DD HH:MM:SS").
func CurrentTimestamp() Field[time.Time] {
	return field[time.Time]{expr: &literalNode{sql: "CURRENT_TIMESTAMP"}, name: "current_timestamp"}
}

// CurrentDate returns the CURRENT_DATE standard SQL value: the current date.
// Both PostgreSQL and SQLite support the spelling; on SQLite the value is UTC
// text ("YYYY-MM-DD").
func CurrentDate() Field[time.Time] {
	return field[time.Time]{expr: &literalNode{sql: "CURRENT_DATE"}, name: "current_date"}
}
