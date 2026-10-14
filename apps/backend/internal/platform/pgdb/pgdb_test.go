package pgdb_test

import (
	"context"
	"testing"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

// TestMigrateKeysEveryOrgTableByOrg runs the boot migration (twice: a restart
// migrates again) and checks the org schema it leaves: every lookup is per
// org, so every primary key, index and foreign key of an org table must lead
// with org_id.
func TestMigrateKeysEveryOrgTableByOrg(t *testing.T) {
	ctx := context.Background()
	dsn := dbtest.DSN(t)
	for range 2 {
		if err := pgdb.Migrate(ctx, dsn); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
	}
	db, err := pgdb.OpenOrg(ctx, dsn, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	check := func(what, query string) int {
		t.Helper()
		rows, err := db.QueryContext(ctx, query)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			var name string
			var first *string
			if err := rows.Scan(&name, &first); err != nil {
				t.Fatal(err)
			}
			n++
			if first == nil || *first != "org_id" {
				t.Errorf("%s %s leads with %v, want org_id", what, name, first)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// goose_db_version is goose's bookkeeping, not org data.
	const orgTables = `n.nspname = 'org' AND c.relkind = 'r' AND c.relname <> 'goose_db_version'`
	attname := func(rel, num string) string {
		return `(SELECT attname::text FROM pg_attribute WHERE attrelid = ` + rel + ` AND attnum = ` + num + `)`
	}
	tables := check("primary key of", `
		SELECT c.relname::text, `+attname("c.oid", "con.conkey[1]")+`
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_constraint con ON con.conrelid = c.oid AND con.contype = 'p'
		WHERE `+orgTables)
	if tables < 10 {
		t.Fatalf("found %d org tables, want the whole org schema", tables)
	}
	check("index", `
		SELECT ic.relname::text, `+attname("c.oid", "i.indkey[0]")+`
		FROM pg_index i JOIN pg_class ic ON ic.oid = i.indexrelid
		JOIN pg_class c ON c.oid = i.indrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE `+orgTables)
	for _, side := range []struct{ rel, key string }{{"con.conrelid", "con.conkey[1]"}, {"con.confrelid", "con.confkey[1]"}} {
		check("foreign key", `
			SELECT con.conname::text, `+attname(side.rel, side.key)+`
			FROM pg_constraint con JOIN pg_class c ON c.oid = con.conrelid JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE con.contype = 'f' AND `+orgTables)
	}
}

func TestOpenerNeedsOrgID(t *testing.T) {
	if _, _, err := pgdb.NewOpener(nil).Open(context.Background(), ""); err == nil {
		t.Fatal("Open with an empty org id succeeded")
	}
}

// TestPoolsPlanWithArguments pins plan_cache_mode: keyset list queries only
// seek their index when the plan sees the cursor arguments.
func TestPoolsPlanWithArguments(t *testing.T) {
	ctx := context.Background()
	db, err := pgdb.OpenOrg(ctx, dbtest.DSN(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var mode string
	if err := db.QueryRowContext(ctx, "SHOW plan_cache_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "force_custom_plan" {
		t.Fatalf("plan_cache_mode = %q, want force_custom_plan", mode)
	}
}
