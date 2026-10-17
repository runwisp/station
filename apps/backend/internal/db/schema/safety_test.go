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

