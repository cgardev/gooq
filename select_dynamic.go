package gooq

import "database/sql"

// Select begins a SELECT whose projection is assembled at run time, producing
// dynamic Record rows. Passing no fields renders SELECT *.
func Select(fields ...AnyField) SelectFromStep[Record] {
	if len(fields) == 0 {
		return newSelect([]node{&literalNode{sql: "*"}}, scanAllColumns)
	}

	projection := make([]node, len(fields))
	for i, f := range fields {
		if isNilNode(f) {
			b := nilSelectBuilder[Record]()
			return wrapFrom(b)
		}
		projection[i] = f
	}
	return newSelect(projection, recordScannerForFields(fields))
}

func recordScannerForFields(fields []AnyField) func(*sql.Rows) (Record, error) {
	if len(fields) == 0 {
		return scanAllColumns
	}
	copied := append([]AnyField(nil), fields...)
	fieldNodes := make([]node, len(copied))
	columns := make([]string, len(copied))
	for i, f := range copied {
		fieldNodes[i] = f
		if !isNilNode(f) {
			columns[i] = f.Name()
		}
	}
	return func(rows *sql.Rows) (Record, error) {
		targets := make([]any, len(copied))
		for i, f := range copied {
			if provider, ok := f.(scanTargetProvider); ok {
				targets[i] = provider.scanTarget()
			} else {
				targets[i] = new(any)
			}
		}
		if err := scanRowForFields(rows, fieldNodes, targets...); err != nil {
			return Record{}, err
		}
		values := make([]any, len(targets))
		for i, target := range targets {
			values[i] = dereference(target)
		}
		return Record{columns: columns, values: values}, nil
	}
}

// scanAllColumns maps a SELECT * or RETURNING * row into a Record using the
// driver's native representations.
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
