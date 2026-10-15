// Package dbtest gives tests throwaway Postgres schemas. A test package's
// TestMain calls Main, which points the package at RUNWISP_TEST_DATABASE_URL
// (`moon run backend:test` starts a dev Postgres when it is unset); Platform
// and Org then hand each test a fresh migrated schema, dropped on cleanup. A
// fresh schema per test keeps tests apart, so org fixtures can all use the
// one OrgID.
package dbtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/db/migrate"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
)

var dsn string

// OrgID is the org the fixture helpers write rows for.
const OrgID = "test-org"

// Main runs the package's tests against RUNWISP_TEST_DATABASE_URL (a database
// with the C collation, see pgdb.CheckDatabase). Call it from TestMain.
func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dsn = os.Getenv("RUNWISP_TEST_DATABASE_URL")
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "dbtest: set RUNWISP_TEST_DATABASE_URL (moon run backend:test starts a dev Postgres)")
		return 1
	}
	return m.Run()
}

// DSN is the test server's connection string. Main must have run.
func DSN(t testing.TB) string {
	t.Helper()
	if dsn == "" {
		t.Fatal("dbtest: no database; call dbtest.Main from the package's TestMain")
	}
	return dsn
}

// Platform returns a fresh schema migrated to the current platform schema.
func Platform(t testing.TB) *sql.DB {
	t.Helper()
	return Schema(t, migrate.Platform)
}

// Org returns a fresh schema migrated to the current org schema.
func Org(t testing.TB) *sql.DB {
	t.Helper()
	return Schema(t, migrate.Org)
}

// Schema creates an empty schema with a random name, applies apply to it and
// returns a pool scoped to it. The schema is dropped and the pool closed on
// cleanup.
func Schema(t testing.TB, apply func(context.Context, *sql.DB) error) *sql.DB {
	t.Helper()
	var b [6]byte
	_, _ = rand.Read(b[:])
	name := "test_" + hex.EncodeToString(b[:])

	admin, err := pgdb.ScopedDB(DSN(t), "")
	if err != nil {
		t.Fatalf("dbtest: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	if _, err := admin.ExecContext(t.Context(), "CREATE SCHEMA "+name); err != nil {
		t.Fatalf("dbtest: create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), "DROP SCHEMA "+name+" CASCADE")
	})

