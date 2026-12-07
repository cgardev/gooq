package gooq

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

var sqlTimestampLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999-0700",
	"2006-01-02 15:04:05.999999999-07",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05",
	"2006-01-02",
}

func isGoMonotonicReading(s string) bool {
	if len(s) < 2 || (s[0] != '+' && s[0] != '-') {
		return false
	}
	intPart, fracPart, hasDot := strings.Cut(s[1:], ".")
	if !isAllASCIIDigits(intPart) {
		return false
	}
	return !hasDot || isAllASCIIDigits(fracPart)
}

func isAllASCIIDigits(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// parseGoTimeString parses Go's time.Time.String() format emitted by drivers
// such as modernc.org/sqlite under default settings:
//
//	2006-01-02 15:04:05[.999999999] -0700 <zone>[ m=±<sec>]
func parseGoTimeString(s string) (time.Time, bool) {
	parts := strings.Split(s, " ")
	if len(parts) == 5 {
		if !strings.HasPrefix(parts[4], "m=") || !isGoMonotonicReading(parts[4][2:]) {
			return time.Time{}, false
		}
		parts = parts[:4]
	}
	if len(parts) != 4 || parts[3] == "" {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02 15:04:05.999999999 -0700", parts[0]+" "+parts[1]+" "+parts[2])
	if err != nil {
		return time.Time{}, false
	}
	return normalizeParsedTime(t), true
}

func normalizeParsedTime(t time.Time) time.Time {
	_, offset := t.Zone()
	if offset == 0 {
		return t.Round(0).UTC()
	}
	return t.Round(0).In(time.FixedZone("", offset))
}

func parseSQLTimestamp(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range sqlTimestampLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return normalizeParsedTime(t), true
		}
	}
	return parseGoTimeString(s)
}

// flexibleTimeTarget lets SQLite text timestamps scan cleanly into Go time.Time
// targets while preserving standard database/sql behavior for native time.Time,
// NULLs, and non-timestamp strings.
type flexibleTimeTarget struct {
	dst any
}

func (f *flexibleTimeTarget) Scan(src any) error {
	switch v := src.(type) {
	case string:
		if t, ok := parseSQLTimestamp(v); ok {
			return sql.ConvertAssign(driver.ScanContext{}, f.dst, t)
		}
	case []byte:
		if t, ok := parseSQLTimestamp(string(v)); ok {
			return sql.ConvertAssign(driver.ScanContext{}, f.dst, t)
		}
	}
	return sql.ConvertAssign(driver.ScanContext{}, f.dst, src)
}

// flexibleRawMessageTarget scans SQLite TEXT, numeric/boolean JSON scalars,
// byte slices (copied), and SQL NULL cleanly into json.RawMessage destinations.
type flexibleRawMessageTarget struct {
	dst any
}

func (f *flexibleRawMessageTarget) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		if p, ok := f.dst.(*json.RawMessage); ok {
			*p = nil
			return nil
		}
		return sql.ConvertAssign(driver.ScanContext{}, f.dst, nil)
	case string:
		return sql.ConvertAssign(driver.ScanContext{}, f.dst, json.RawMessage(v))
	case []byte:
		return f.scanBytes(v)
	case int64:
		return sql.ConvertAssign(driver.ScanContext{}, f.dst, json.RawMessage(strconv.AppendInt(nil, v, 10)))
	case float64:
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			return sql.ConvertAssign(driver.ScanContext{}, f.dst, json.RawMessage(strconv.AppendFloat(nil, v, 'g', -1, 64)))
		}
	case bool:
		return sql.ConvertAssign(driver.ScanContext{}, f.dst, json.RawMessage(strconv.AppendBool(nil, v)))
	}
	return sql.ConvertAssign(driver.ScanContext{}, f.dst, src)
}

func (f *flexibleRawMessageTarget) scanBytes(v []byte) error {
	if v == nil {
		return sql.ConvertAssign(driver.ScanContext{}, f.dst, json.RawMessage(nil))
	}
	cp := make(json.RawMessage, len(v))
	copy(cp, v)
	return sql.ConvertAssign(driver.ScanContext{}, f.dst, cp)
}

func wrapScanTarget(dst any) sql.Scanner {
	switch dst.(type) {
	case *time.Time, **time.Time, *sql.Null[time.Time], **sql.Null[time.Time], *sql.NullTime, **sql.NullTime:
		return &flexibleTimeTarget{dst: dst}
	case *json.RawMessage, **json.RawMessage, *sql.Null[json.RawMessage], **sql.Null[json.RawMessage]:
		return &flexibleRawMessageTarget{dst: dst}
	default:
		return wrapPGArrayScanTarget(dst)
	}
}

func cloneRawBytes(b sql.RawBytes) sql.RawBytes {
	if b == nil {
		return nil
	}
	cp := make(sql.RawBytes, len(b))
	copy(cp, b)
	return cp
}

func detachRawBytes(dst any) {
	switch p := dst.(type) {
	case *sql.RawBytes:
		*p = cloneRawBytes(*p)
	case **sql.RawBytes:
		if *p != nil {
			**p = cloneRawBytes(**p)
		}
	case *sql.Null[sql.RawBytes]:
		if p != nil && p.Valid {
			p.V = cloneRawBytes(p.V)
		}
	case **sql.Null[sql.RawBytes]:
		if p != nil && *p != nil && (*p).Valid {
			(*p).V = cloneRawBytes((*p).V)
		}
	}
}

// fieldScanner is optionally implemented by projected fields (such as
// ConvertedField) that transform a scanned database value into a custom Go type.
type fieldScanner interface {
	wrapScanDest(dst any) sql.Scanner
}

// scanRow runs rows.Scan into dst with SQLite timestamp/JSON flexibility,
// PostgreSQL array parsing, and copies any driver-owned sql.RawBytes buffers so
// later rows cannot overwrite earlier rows.
func scanRow(rows *sql.Rows, dst ...any) error {
	return scanRowForFields(rows, nil, dst...)
}

// scanRowForFields runs rows.Scan into dst, giving projected fields implementing
// fieldScanner first opportunity to wrap their destination target.
func scanRowForFields(rows *sql.Rows, fields []node, dst ...any) error {
	scanDst := dst
	var wrapped []any
	for i, d := range dst {
		var wt sql.Scanner
		if i < len(fields) {
			if fs, ok := fields[i].(fieldScanner); ok {
				wt = fs.wrapScanDest(d)
			}
		}
		if wt == nil {
			wt = wrapScanTarget(d)
		}
		if wt != nil {
			if wrapped == nil {
				wrapped = make([]any, len(dst))
				copy(wrapped, dst)
			}
			wrapped[i] = wt
		}
	}
	if wrapped != nil {
		scanDst = wrapped
	}
	if err := rows.Scan(scanDst...); err != nil {
		return err
	}
	for _, d := range dst {
		detachRawBytes(d)
	}
	return nil
}
