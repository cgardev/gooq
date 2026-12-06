package gooq

import (
	"errors"
	"fmt"
	"testing"
)

type fakePGError struct {
	state string
	msg   string
}

func (e *fakePGError) Error() string    { return e.msg }
func (e *fakePGError) SQLState() string { return e.state }

type fakePQCode string

type fakePQError struct {
	Code fakePQCode
}

func (e *fakePQError) Error() string { return "pq: " + string(e.Code) }

type fakeSQLiteErr struct {
	code int
}

func (e *fakeSQLiteErr) Error() string { return fmt.Sprintf("sqlite error (%d)", e.code) }
func (e *fakeSQLiteErr) Code() int     { return e.code }

func TestTranslateError(t *testing.T) {
	if TranslateError(nil) != nil {
		t.Fatal("TranslateError(nil) must return nil")
	}

	cases := []struct {
		name string
		in   error
		want error
	}{
		{"pg unique", &fakePGError{state: "23505", msg: "dup"}, ErrUniqueViolation},
		{"pg fk", &fakePGError{state: "23503", msg: "fk"}, ErrForeignKeyViolation},
		{"pg not null", &fakePGError{state: "23502", msg: "nn"}, ErrNotNullViolation},
		{"pg check", &fakePGError{state: "23514", msg: "chk"}, ErrCheckViolation},
		{"pg serialization", &fakePGError{state: "40001", msg: "ser"}, ErrSerializationFailure},
		{"pg deadlock", &fakePGError{state: "40P01", msg: "dl"}, ErrDeadlock},
		{"pg wrapped", fmt.Errorf("exec: %w", &fakePGError{state: "23505", msg: "dup"}), ErrUniqueViolation},
		{"pq unique", &fakePQError{Code: "23505"}, ErrUniqueViolation},
		{"sqlite unique", &fakeSQLiteErr{code: 2067}, ErrUniqueViolation},
		{"sqlite pk", &fakeSQLiteErr{code: 1555}, ErrUniqueViolation},
		{"sqlite rowid", &fakeSQLiteErr{code: 2579}, ErrUniqueViolation},
		{"sqlite fk", &fakeSQLiteErr{code: 787}, ErrForeignKeyViolation},
		{"sqlite not null", &fakeSQLiteErr{code: 1299}, ErrNotNullViolation},
		{"sqlite check", &fakeSQLiteErr{code: 275}, ErrCheckViolation},
		{"sqlite busy", &fakeSQLiteErr{code: 5}, ErrSerializationFailure},
		{"sqlite locked", &fakeSQLiteErr{code: 6}, ErrSerializationFailure},
		{"sqlite busy snapshot", &fakeSQLiteErr{code: 517}, ErrSerializationFailure},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := TranslateError(tc.in)
			if !errors.Is(got, tc.want) {
				t.Fatalf("TranslateError(%v) = %v, want sentinel %v", tc.in, got, tc.want)
			}
			if !errors.Is(got, tc.in) {
				t.Fatalf("TranslateError dropped original error chain: %v", got)
			}
			// Idempotent: translating again does not double-wrap.
			if again := TranslateError(got); again != got {
				t.Errorf("TranslateError not idempotent: %v != %v", again, got)
			}
		})
	}

	// Unknown errors pass through unchanged.
	other := errors.New("other error")
	if got := TranslateError(other); got != other {
		t.Errorf("unknown error modified: %v", got)
	}
	unknownPG := &fakePGError{state: "42P01", msg: "undefined_table"}
	if got := TranslateError(unknownPG); got != unknownPG {
		t.Errorf("unmapped PG error modified: %v", got)
	}
	unknownSQLite := &fakeSQLiteErr{code: 9999}
	if got := TranslateError(unknownSQLite); got != unknownSQLite {
		t.Errorf("unmapped SQLite error modified: %v", got)
	}

	// Struct with nil embedded pointer containing Code field must not panic.
	if got := TranslateError(nilEmbeddedError{}); got == nil {
		t.Error("expected non-nil error")
	}
}

type nilEmbeddedFields struct{ Code string }
type nilEmbeddedError struct{ *nilEmbeddedFields }

func (nilEmbeddedError) Error() string { return "nil embedded" }
