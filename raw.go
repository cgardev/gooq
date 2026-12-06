package gooq

import "strings"

// Raw is an escape hatch that splices verbatim SQL into the query as a typed
// field, binding no arguments. The text is emitted exactly as given, so the
// caller is responsible for any required quoting and for the dialect
// portability of the fragment.
func Raw[T any](sql string) Field[T] {
	return field[T]{expr: &literalNode{sql: sql}, name: ""}
}

// RawCondition is an escape hatch that splices verbatim SQL into the query as a
// boolean predicate, binding no arguments.
func RawCondition(sql string) Condition {
	return newCondition(&literalNode{sql: sql})
}

// RawValue is an escape hatch that splices verbatim SQL into the query as a
// typed field while binding the supplied arguments. Each '?' marker in the SQL
// text is replaced, in order, by the active dialect's placeholder and consumes
// one argument from args. Surplus markers or surplus arguments are tolerated:
// extra markers render with no bound value and extra arguments are ignored, so
// the marker count and argument count are expected to match.
func RawValue[T any](sql string, args ...any) Field[T] {
	return field[T]{expr: &rawValueNode{sql: sql, args: args}, name: ""}
}

// rawValueNode renders verbatim SQL while interleaving dialect placeholders for
// each '?' marker and binding the corresponding argument in order.
type rawValueNode struct {
	sql  string
	args []any
}

func skipSQLQuotedOrComment(sql string, i int) int {
	n := len(sql)
	c := sql[i]
	if c == '\'' || c == '"' {
		for j := i + 1; j < n; j++ {
			if sql[j] == c {
				if j+1 < n && sql[j+1] == c {
					j++
					continue
				}
				return j + 1
			}
		}
		return n
	}
	if c == '-' && i+1 < n && sql[i+1] == '-' {
		if nl := strings.IndexByte(sql[i+2:], '\n'); nl >= 0 {
			return i + 2 + nl + 1
		}
		return n
	}
	if c == '/' && i+1 < n && sql[i+1] == '*' {
		if end := strings.Index(sql[i+2:], "*/"); end >= 0 {
			return i + 2 + end + 2
		}
		return n
	}
	return i
}

func (r *rawValueNode) render(b *builder) {
	argIdx := 0
	segStart := 0
	for i := 0; i < len(r.sql); {
		if next := skipSQLQuotedOrComment(r.sql, i); next != i {
			i = next
			continue
		}
		if r.sql[i] != '?' {
			i++
			continue
		}
		b.writeString(r.sql[segStart:i])
		if argIdx >= len(r.args) {
			b.setError(ErrRawArgMismatch)
			return
		}
		b.bind(r.args[argIdx])
		argIdx++
		i++
		segStart = i
	}
	if argIdx != len(r.args) {
		b.setError(ErrRawArgMismatch)
		return
	}
	b.writeString(r.sql[segStart:])
}
