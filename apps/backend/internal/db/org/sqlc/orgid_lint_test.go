package orgsqlc

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

var (
	queryName   = regexp.MustCompile(`(?m)^-- name: (\w+)`)
	sqlComment  = regexp.MustCompile(`--[^\n]*`)
	orgIDColumn = regexp.MustCompile(`\borg_id\b`)
)

// queriesWithoutOrgID returns the names of the queries in src (a sqlc query
// file) whose SQL, comments aside, never mentions org_id, and how many
// queries src holds.
func queriesWithoutOrgID(src string) (missing []string, total int) {
	names := queryName.FindAllStringSubmatchIndex(src, -1)
	for i, m := range names {
		end := len(src)
		if i+1 < len(names) {
			end = names[i+1][0]
		}
		if !orgIDColumn.MatchString(sqlComment.ReplaceAllString(src[m[1]:end], "")) {
			missing = append(missing, src[m[2]:m[3]])
		}
	}
	return missing, len(names)
}

// Every org shares the org tables, so a query that never mentions org_id
// reads or writes every org's rows. Each query in ../queries must filter on
// (or, for an INSERT, set) org_id.
func TestEveryOrgQueryUsesOrgID(t *testing.T) {
	files, err := filepath.Glob("../queries/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no query files: %v", err)
	}
	total := 0
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		missing, n := queriesWithoutOrgID(string(src))
		total += n
		for _, name := range missing {
			t.Errorf("%s: query %s never references org_id", filepath.Base(f), name)
		}
	}
	if total == 0 {
		t.Fatal("found no queries")
	}
}

func TestQueriesWithoutOrgIDSample(t *testing.T) {
	src := `-- name: Scoped :one
SELECT * FROM runners WHERE org_id = $1 AND id = $2;

-- name: Unscoped :one
-- A comment naming org_id does not count.
SELECT * FROM runners WHERE id = $1;
`
	if missing, n := queriesWithoutOrgID(src); n != 2 || !slices.Equal(missing, []string{"Unscoped"}) {
		t.Fatalf("missing = %v of %d, want [Unscoped] of 2", missing, n)
	}
}
