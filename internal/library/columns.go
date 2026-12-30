package library

import "strings"

// column is one column of models in one shape of its row: the SQL that names
// it, and where that shape's struct holds it. A shape's columns are written
// once, as a table of these, and its SQL text and its Scan targets or
// arguments are made from the table: nothing agrees by counting, and a new
// column is one line.
type column[T any] struct {
	sql  string
	at   func(*T) any // a pointer to scan into, or the value to write
	wrap bool         // the SQL text starts a new line before it
}

// columnList is the columns' SQL, in order, for a SELECT or an INSERT.
func columnList[T any](cols []column[T]) string {
	var b strings.Builder
	for i, c := range cols {
		switch {
		case i == 0:
		case c.wrap:
			b.WriteString(",\n\t")
		default:
			b.WriteString(", ")
		}
		b.WriteString(c.sql)
	}
	return b.String()
}

// columnValues is what at answers for each column of v, in order.
func columnValues[T any](cols []column[T], v *T) []any {
	out := make([]any, len(cols))
	for i, c := range cols {
		out[i] = c.at(v)
	}
	return out
}
