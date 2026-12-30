package orgrepo

import (
	"context"
	"strconv"
)

// orgTables is every table of the org schema, each child before the parents
// its foreign keys point at, so deleting in this order never waits on a
// cascade into a table still to come. A new org table must be added here:
// TestOrgTablesListed compares this list with the migrated schema.
var orgTables = []string{
	"log_index_entries",
	"log_index_shards",
	"execution_events",
	"execution_usage",
	"executions",
	"runner_connections",
	"schedules",
	"task_triggers",
	"task_changes",
	"tasks",
	"runner_tokens",
	"usage_minutes",
	"usage_totals",
	"usage_daemons",
	"runners",
	"notifiers",
	"notification_routes",
	"notification_mutes",
	"checkin_pings",
	"checkin_hosts",
	"checkins",
	"notification_reads",
	"notifications",
	"org_settings",
	"audit_events",
}

// orgDeleteBatch caps the rows one DeleteOrgData statement removes.
const orgDeleteBatch = 5000

// DeleteOrgData removes every row the org owns, for an org that is being
// deleted: each table in orgTables, at most orgDeleteBatch rows per
// statement, so no single statement holds a large org's rows for long. The
// statements only ever lock this org's rows. It is not one transaction: a
// failure part-way leaves less data behind, and running it again finishes
// the job.
func (r *Repo) DeleteOrgData(ctx context.Context) error {
	for _, table := range orgTables {
		// The table name comes from orgTables, never from input.
		q := "DELETE FROM " + table + " WHERE ctid = ANY(ARRAY(SELECT ctid FROM " + table +
			" WHERE org_id = $1 LIMIT " + strconv.Itoa(orgDeleteBatch) + "))"
		for {
			res, err := r.db.ExecContext(ctx, q, r.orgID)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n < orgDeleteBatch {
				break
			}
		}
	}
	return nil
}
