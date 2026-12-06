package gooq

import (
	"errors"
	"fmt"
	"reflect"
)

type sqlStateError interface {
	SQLState() string
}

type sqliteCodeError interface {
	Code() int
}

var translatedSentinels = []error{
	ErrUniqueViolation,
	ErrForeignKeyViolation,
	ErrNotNullViolation,
	ErrCheckViolation,
	ErrSerializationFailure,
	ErrDeadlock,
}

// TranslateError maps PostgreSQL SQLSTATE codes and SQLite extended error codes
// to portable gooq sentinel errors while preserving the original driver error
// chain for errors.Is and errors.As. It requires zero third-party driver imports.
func TranslateError(err error) error {
	if err == nil || hasTranslatedSentinel(err) {
		return err
	}
	if sentinel := classifySQLState(extractSQLState(err)); sentinel != nil {
		return fmt.Errorf("%w: %w", sentinel, err)
	}
	if code, ok := extractSQLiteCode(err); ok {
		if sentinel := classifySQLiteCode(code); sentinel != nil {
			return fmt.Errorf("%w: %w", sentinel, err)
		}
	}
	return err
}

func hasTranslatedSentinel(err error) bool {
	for _, s := range translatedSentinels {
		if errors.Is(err, s) {
			return true
		}
	}
	return false
}

func extractSQLState(err error) string {
	var stateErr sqlStateError
	if errors.As(err, &stateErr) {
		return stateErr.SQLState()
	}
	return extractPQCode(err)
}

// extractPQCode inspects wrapped errors for a lib/pq-style direct exported
// string field named Code of length 5 without importing github.com/lib/pq.
// Iterating direct fields avoids reflect.Value.FieldByName panicking on nil
// embedded struct pointers.
func extractPQCode(err error) string {
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		rv := reflect.ValueOf(cur)
		if rv.Kind() == reflect.Pointer {
			if rv.IsNil() {
				continue
			}
			rv = rv.Elem()
		}
		if rv.Kind() != reflect.Struct {
			continue
		}
		rt := rv.Type()
		for i := 0; i < rt.NumField(); i++ {
			sf := rt.Field(i)
			if sf.Name == "Code" && sf.IsExported() {
				fv := rv.Field(i)
				if fv.Kind() == reflect.String && fv.Len() == 5 {
					return fv.String()
				}
			}
		}
	}
	return ""
}

func extractSQLiteCode(err error) (int, bool) {
	var codeErr sqliteCodeError
	if errors.As(err, &codeErr) {
		return codeErr.Code(), true
	}
	return 0, false
}

func classifySQLState(state string) error {
	switch state {
	case "23505":
		return ErrUniqueViolation
	case "23503":
		return ErrForeignKeyViolation
	case "23502":
		return ErrNotNullViolation
	case "23514":
		return ErrCheckViolation
	case "40001":
		return ErrSerializationFailure
	case "40P01":
		return ErrDeadlock
	default:
		return nil
	}
}

func classifySQLiteCode(code int) error {
	switch code {
	case 1555, 2067, 2579: // PRIMARYKEY, UNIQUE, ROWID
		return ErrUniqueViolation
	case 787: // FOREIGNKEY
		return ErrForeignKeyViolation
	case 1299: // NOTNULL
		return ErrNotNullViolation
	case 275: // CHECK
		return ErrCheckViolation
	case 5, 6, 517: // BUSY, LOCKED, BUSY_SNAPSHOT
		return ErrSerializationFailure
	default:
		return nil
	}
}
