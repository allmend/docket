package store

import (
	"context"
	"os"
	"strings"
	"testing"
)

// A new date or timestamp column has to be added to RewindOrg, or the sample
// data gets events out of order.
func TestRewindOrg_CoversEveryDateColumn(t *testing.T) {
	requireStore(t)
	src, err := os.ReadFile("rewind.go")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := testPool.Query(context.Background(), `
		SELECT c.table_name, c.column_name FROM information_schema.columns c
		JOIN information_schema.tables t USING (table_schema, table_name)
		WHERE c.table_schema = 'public' AND t.table_type = 'BASE TABLE'
		  AND c.data_type IN ('timestamp with time zone', 'timestamp without time zone', 'date')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var table, col string
		if err := rows.Scan(&table, &col); err != nil {
			t.Fatal(err)
		}
		n++
		_, stmt, ok := strings.Cut(string(src), "UPDATE "+table+" SET ")
		stmt, _, _ = strings.Cut(stmt, " WHERE ")
		if !ok || !strings.Contains(stmt, col+" = "+col+" - ") {
			t.Errorf("RewindOrg does not move %s.%s", table, col)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("found no date columns")
	}
}
