package orgrepo

import (
	"context"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/db/dbtest"
)

// Two orgs share the tables with the same ids: each repo sees only its own
// org, and deleting one org's data empties every org table of it while the
// other org's rows stay.
func TestOrgsShareTablesApart(t *testing.T) {
	r := openOrgSchemaRepo(t)
	other := New(r.db, "other-org", nil)
	ctx := context.Background()
	dbtest.SeedEveryOrgTable(t, r.db, dbtest.OrgID)
	dbtest.SeedEveryOrgTable(t, r.db, "other-org")
	if _, err := r.db.ExecContext(ctx, `UPDATE executions SET status = 'err' WHERE org_id = 'other-org'`); err != nil {
		t.Fatal(err)
	}

	if e, err := other.GetExecutionByID(ctx, "e1"); err != nil || e.Status != "err" {
		t.Fatalf("other org's e1 = %+v, %v; want its own err row", e, err)
	}
	if e, err := r.GetExecutionByID(ctx, "e1"); err != nil || e.Status != "ok" {
		t.Fatalf("test org's e1 = %+v, %v; want its own ok row", e, err)
	}

	if err := r.DeleteOrgData(ctx); err != nil {
		t.Fatalf("DeleteOrgData: %v", err)
	}
	if err := r.DeleteOrgData(ctx); err != nil {
		t.Fatalf("DeleteOrgData again: %v", err)
	}
	for _, table := range orgTables {
		var mine, theirs int
		if err := r.db.QueryRowContext(ctx,
			`SELECT count(*) FILTER (WHERE org_id = $1), count(*) FILTER (WHERE org_id = 'other-org') FROM `+table,
			dbtest.OrgID).Scan(&mine, &theirs); err != nil {
			t.Fatal(err)
		}
		if mine != 0 || theirs == 0 {
			t.Errorf("%s: deleted org has %d rows, other org %d; want 0 and some", table, mine, theirs)
		}
	}
}

// TestOrgTablesListed fails when an org table is missing from orgTables (or
// one listed there no longer exists), so DeleteOrgData never leaves a new
// table's rows behind.
func TestOrgTablesListed(t *testing.T) {
	r := openOrgSchemaRepo(t)
	rows, err := r.db.QueryContext(t.Context(), `SELECT table_name FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' AND table_name <> 'goose_db_version'
		ORDER BY table_name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got = append(got, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := slices.Sorted(slices.Values(orgTables))
	if !slices.Equal(got, want) {
		t.Errorf("org schema tables = %v, orgTables = %v; add the new table to orgTables", got, want)
	}
}
