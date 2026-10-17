package schema

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// Migrations run at boot against a live database: during an upgrade the old
// instance keeps serving while the new one migrates. So no migration may hold
// a lock that blocks writes for long, and checkMigration rejects the
// statements that do: a plain CREATE INDEX (blocks writes for the whole
// build), a column type change or SET NOT NULL (rewrite or full scan under an
// exclusive lock), a NOT NULL column without a default, a constraint
// validated in the same step (scans the table under lock; add it NOT VALID,
// then VALIDATE CONSTRAINT separately), a rename (breaks the instance still
// running the old queries), and VACUUM FULL / CLUSTER / LOCK TABLE.
//
// A statement the author has checked anyway (a table known to be tiny, say)
// carries `-- migration-safety: allow <reason>` above it. The 001 baselines
// create empty tables and are exempt.

// allowEscape marks a statement as checked by hand; the reason is mandatory.
var allowEscape = regexp.MustCompile(`(?m)^\s*--\s*migration-safety:\s*allow\s+\S`)

var safetyRules = []struct {
	name string
	bad  func(stmt string, noTx bool) bool
}{
	{"CREATE INDEX without CONCURRENTLY", func(s string, _ bool) bool {
		return regexp.MustCompile(`\bCREATE (UNIQUE )?INDEX\b`).MatchString(s) && !strings.Contains(s, "CONCURRENTLY")
	}},
	{"CONCURRENTLY without -- +goose NO TRANSACTION", func(s string, noTx bool) bool {
		return strings.Contains(s, "CONCURRENTLY") && !noTx
	}},
	{"ALTER COLUMN ... TYPE", match(`\bALTER (COLUMN )?\S+ (SET DATA )?TYPE\b`)},
	{"ADD COLUMN ... NOT NULL without DEFAULT", func(s string, _ bool) bool {
		for _, clause := range addClauses(s) {
			if !isConstraintClause(clause) && strings.Contains(clause, "NOT NULL") && !strings.Contains(clause, "DEFAULT") {
				return true
			}
		}
		return false
	}},
	{"ADD CONSTRAINT (FOREIGN KEY or CHECK) without NOT VALID", func(s string, _ bool) bool {
		for _, clause := range addClauses(s) {
			if isConstraintClause(clause) && (strings.Contains(clause, "FOREIGN KEY") || strings.Contains(clause, "CHECK")) &&
				!strings.Contains(clause, "NOT VALID") {
				return true
			}
		}
		return false
	}},
	{"RENAME", match(`\bRENAME\b`)},
	{"SET NOT NULL", match(`\bSET NOT NULL\b`)},
	{"VACUUM FULL", match(`\bVACUUM\b.*\bFULL\b`)},
	{"CLUSTER", match(`\bCLUSTER\b`)},
	{"LOCK TABLE", match(`(^|\s)LOCK\b`)},
}

func match(re string) func(string, bool) bool {
	r := regexp.MustCompile(re)
	return func(s string, _ bool) bool { return r.MatchString(s) }
}

// addClauses splits an ALTER TABLE into the text after each ADD.
func addClauses(stmt string) []string {
	parts := regexp.MustCompile(`\bADD\b`).Split(stmt, -1)
	return parts[1:]
}

func isConstraintClause(clause string) bool {
	c := strings.TrimSpace(clause)
	for _, p := range []string{"CONSTRAINT", "FOREIGN KEY", "CHECK", "PRIMARY KEY", "UNIQUE"} {
		if strings.HasPrefix(c, p) {
			return true
		}
	}
	return false
}

var (
	lineComment   = regexp.MustCompile(`--[^\n]*`)
	stringLiteral = regexp.MustCompile(`'(?:[^']|'')*'`)
	whitespace    = regexp.MustCompile(`\s+`)
)

// checkMigration returns one "rule: statement" line per unsafe statement in
// the Up section of the migration src.
func checkMigration(src string) []string {
	noTx := strings.Contains(src, "-- +goose NO TRANSACTION")
	up := src
	if i := strings.Index(up, "-- +goose Down"); i >= 0 {
		up = up[:i]
	}
	var problems []string
	for _, raw := range strings.Split(up, ";") {
		if allowEscape.MatchString(raw) {
			continue
		}
		stmt := lineComment.ReplaceAllString(raw, " ")
		stmt = stringLiteral.ReplaceAllString(stmt, "''")
		stmt = strings.TrimSpace(whitespace.ReplaceAllString(strings.ToUpper(stmt), " "))
		if stmt == "" {
			continue
		}
		for _, rule := range safetyRules {
			if rule.bad(stmt, noTx) {
				problems = append(problems, rule.name+": "+stmt)
			}
		}
	}
	return problems
}

func TestMigrationsAreSafe(t *testing.T) {
	for _, fsys := range []fs.FS{PlatformFS, OrgFS} {
		files, err := fs.Glob(fsys, "*/*.sql")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "/001_baseline.sql") {
				continue
			}
			src, err := fs.ReadFile(fsys, name)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range checkMigration(string(src)) {
				t.Errorf("%s: %s", name, p)
			}
		}
	}
}

// The checker itself: each bad statement is caught, its safe form passes.
func TestCheckMigrationCatchesUnsafeStatements(t *testing.T) {
	bad := `-- +goose Up
CREATE INDEX idx_a ON runners (org_id, enabled);
ALTER TABLE runners ALTER COLUMN type TYPE varchar(20);
ALTER TABLE runners ADD COLUMN zone TEXT NOT NULL;
ALTER TABLE tasks ADD CONSTRAINT fk_x FOREIGN KEY (org_id, runner_id) REFERENCES runners (org_id, id);
ALTER TABLE tasks ADD CONSTRAINT ck_x CHECK (priority >= 0);
ALTER TABLE tasks RENAME COLUMN name TO title;
ALTER TABLE tasks ALTER COLUMN script SET NOT NULL;
VACUUM FULL executions;
CLUSTER executions USING executions_pkey;
LOCK TABLE executions IN ACCESS EXCLUSIVE MODE;
CREATE INDEX CONCURRENTLY idx_b ON runners (org_id, type);
`
	if got := checkMigration(bad); len(got) != 11 {
		t.Errorf("caught %d problems, want 11:\n%s", len(got), strings.Join(got, "\n"))
	}

	safe := `-- +goose NO TRANSACTION
-- +goose Up
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON runners (org_id, enabled);
ALTER TABLE runners ADD COLUMN zone TEXT NOT NULL DEFAULT '', ADD COLUMN note TEXT;
ALTER TABLE tasks ADD CONSTRAINT fk_x FOREIGN KEY (org_id, runner_id) REFERENCES runners (org_id, id) NOT VALID;
ALTER TABLE tasks VALIDATE CONSTRAINT fk_x;
UPDATE tasks SET description = 'rename me' WHERE description IS NULL;
-- migration-safety: allow org_settings holds one row per org
ALTER TABLE org_settings ALTER COLUMN log_storage SET NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY idx_a;
ALTER TABLE tasks RENAME COLUMN title TO name;
`
	if got := checkMigration(safe); len(got) != 0 {
		t.Errorf("flagged safe statements:\n%s", strings.Join(got, "\n"))
	}
}
