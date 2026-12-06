package gooq

import "database/sql"

// Select begins a SELECT whose projection is assembled at run time, producing
// dynamic Record rows. It is the counterpart of jOOQ's
// DSL.select(SelectFieldOrAsterisk...) for projections whose arity only becomes
// known at run time — for example a GROUP BY column set derived from a request.
// When the projection is fixed at compile time, the typed Select1 through
// Select22 constructors remain preferable because they preserve each column's
// Go type positionally.
//
// Every projected field that carries a Go element type — every Field[T],
// including aliased fields and the Raw and RawValue escape hatches — is scanned
// into a value of that type, so the Record values match the values the
// equivalent typed projection would produce, independent of the driver's native
// representations. A projected field without a typed backing is scanned into
// the driver's native representation. As in the typed constructors, a SQL NULL
// scanned into a non-nullable element type is an error; nullable columns are
// projected with a pointer or sql.Null* element type.
//
// Passing no fields mirrors the reference's empty-select convenience and
// renders SELECT *. The column names are then taken from the result set and
// every value carries the driver's native representation.
func Select(fields ...AnyField) SelectFromStep[Record] {
	if len(fields) == 0 {
		return newSelect([]node{&literalNode{sql: "*"}}, scanAllColumns)
	}

	projection := make([]node, len(fields))
	columns := make([]string, len(fields))
	for i, f := range fields {
		projection[i] = f
		columns[i] = f.Name()
	}

	scan := func(rows *sql.Rows) (Record, error) {
		targets := make([]any, len(fields))
		for i, f := range fields {
			if provider, ok := f.(scanTargetProvider); ok {
				targets[i] = provider.scanTarget()
			} else {
				targets[i] = new(any)
			}
		}
		if err := scanRow(rows, targets...); err != nil {
			return Record{}, err
		}
		values := make([]any, len(targets))
		for i, target := range targets {
			values[i] = dereference(target)
		}
		return Record{columns: columns, values: values}, nil
	}
	return newSelect(projection, scan)
}

// scanAllColumns maps a SELECT * row into a Record: the column names come from
// the result set and every value carries the driver's native representation,
// because an asterisk projection declares no typed fields to scan into.
func scanAllColumns(rows *sql.Rows) (Record, error) {
	columns, err := rows.Columns()
	if err != nil {
		return Record{}, err
	}
	targets := make([]any, len(columns))
	for i := range targets {
		targets[i] = new(any)
	}
	if err := scanRow(rows, targets...); err != nil {
		return Record{}, err
	}
	values := make([]any, len(targets))
	for i, target := range targets {
		values[i] = *(target.(*any))
	}
	return Record{columns: columns, values: values}, nil
}
