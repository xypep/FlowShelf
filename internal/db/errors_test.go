package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestConstraintErrorClassification(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	schema := `
		CREATE TABLE parent (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE);
		CREATE TABLE child_plain    (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id));
		CREATE TABLE child_restrict (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id) ON DELETE RESTRICT);
		CREATE TABLE guarded (id INTEGER PRIMARY KEY);
		CREATE TRIGGER guarded_no_delete BEFORE DELETE ON guarded BEGIN SELECT RAISE(ABORT, 'rows are permanent'); END;
		INSERT INTO parent (id, name) VALUES (1, 'plain'), (2, 'restrict'), (3, 'free');
		INSERT INTO child_plain (parent_id) VALUES (1);
		INSERT INTO child_restrict (parent_id) VALUES (2);
		INSERT INTO guarded (id) VALUES (1);`
	if _, err := conn.ExecContext(ctx, schema); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		statement  string
		wantUnique bool
		wantFK     bool
	}{
		{"duplicate unique value", `INSERT INTO parent (name) VALUES ('plain')`, true, false},
		{"duplicate primary key", `INSERT INTO parent (id, name) VALUES (1, 'other')`, true, false},
		{"row pointing to nothing", `INSERT INTO child_plain (parent_id) VALUES (999)`, false, true},
		{"row pointing to nothing (restrict table)", `INSERT INTO child_restrict (parent_id) VALUES (999)`, false, true},
		{"delete referenced row", `DELETE FROM parent WHERE id = 1`, false, true},
		{"delete referenced row, ON DELETE RESTRICT", `DELETE FROM parent WHERE id = 2`, false, true},
		{"update key of referenced row, RESTRICT table", `UPDATE parent SET id = 20 WHERE id = 2`, false, true},
		{"a real trigger is not a foreign key problem", `DELETE FROM guarded WHERE id = 1`, false, false},
		{"NOT NULL is neither", `INSERT INTO parent (name) VALUES (NULL)`, false, false},
	}
	for _, tc := range cases {
		_, err := conn.ExecContext(ctx, tc.statement)
		if err == nil {
			t.Errorf("%s: statement succeeded, expected a constraint error", tc.name)
			continue
		}
		// Callers see the error wrapped with context.
		wrapped := fmt.Errorf("doing something: %w", err)
		if got := IsUniqueViolation(wrapped); got != tc.wantUnique {
			t.Errorf("%s: IsUniqueViolation = %v, want %v (%v)", tc.name, got, tc.wantUnique, err)
		}
		if got := IsForeignKeyViolation(wrapped); got != tc.wantFK {
			t.Errorf("%s: IsForeignKeyViolation = %v, want %v (%v)", tc.name, got, tc.wantFK, err)
		}
	}

	// Nothing was changed by the refused statements.
	var parents, guarded int
	if err := conn.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM parent), (SELECT COUNT(*) FROM guarded)`).Scan(&parents, &guarded); err != nil {
		t.Fatal(err)
	}
	if parents != 3 || guarded != 1 {
		t.Errorf("rows after refused statements: parent = %d, guarded = %d", parents, guarded)
	}
	// An unreferenced row deletes fine.
	if _, err := conn.ExecContext(ctx, `DELETE FROM parent WHERE id = 3`); err != nil {
		t.Errorf("delete unreferenced row: %v", err)
	}

	for name, err := range map[string]error{"nil": nil, "other error": errors.New("boom")} {
		if IsUniqueViolation(err) || IsForeignKeyViolation(err) {
			t.Errorf("%s classified as a constraint violation", name)
		}
	}
}
