package orgpurge

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	platformrepo "github.com/runwisp/station-backend/internal/db/platform/repo"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/fsblob"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

type topics []string

func (p *topics) Publish(_ context.Context, topic string, _ any) error {
	*p = append(*p, topic)
	return nil
}

// A purge empties every org table of the deleted org (and only that org),
// deletes its log archives, drops its members and roles and leaves a
// tombstone, then announces the org again.
func TestPurgeRemovesOrgRowsAndArchives(t *testing.T) {
	ctx := t.Context()
	now := time.Now()
	plat := platformrepo.New(dbtest.Platform(t), nil)
	uid := "u1"
	if _, err := plat.InsertUser(ctx, domain.User{ID: uid, Name: "U", Email: "u@x.com", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := plat.InsertOrganization(ctx, domain.Organization{ID: "gone", Name: "Gone", Status: domain.OrgDeleting, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := plat.InsertRole(ctx, domain.Role{ID: "owner", OrgID: "gone", Name: "Owner", Permissions: []string{"*"}, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := plat.InsertMember(ctx, domain.Member{ID: "m1", OrgID: "gone", UserID: &uid, Roles: []string{"owner"}, Permissions: []string{}, Status: domain.MemberActive, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	orgDB := dbtest.Org(t)
	dbtest.SeedEveryOrgTable(t, orgDB, "gone")
	dbtest.SeedEveryOrgTable(t, orgDB, "kept")

	blobs := t.TempDir()
	store := fsblob.New(blobs, "", []byte("key"))
	key := logobject.LogObjectKey("gone", "e1", now)
	archive := filepath.Join(blobs, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(archive), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, []byte("log"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := orgDB.ExecContext(ctx, `UPDATE executions SET log_path = $1 WHERE org_id = 'gone'`, key); err != nil {
		t.Fatal(err)
	}
	// An object no row points to goes too; another org's stays.
	orphan := filepath.Join(blobs, "gone", "chunks", "e9", "000001")
	kept := filepath.Join(blobs, "kept", "2026-01", "e2")
	for _, f := range []string{orphan, kept} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("log"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var published topics
	p := New(Deps{
		Platform:  plat,
		Repos:     orgrepo.NewFor[OrgRepo](pgdb.NewOpener(orgDB), nil),
		Blobs:     store,
		Publisher: &published,
		Clock:     timex.System(),
	})
	if err := p.Purge(ctx, "gone"); err != nil {
		t.Fatalf("Purge: %v", err)
	}

	rows, err := orgDB.QueryContext(ctx, `SELECT table_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND column_name = 'org_id'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	_ = rows.Close()
	for _, table := range tables {
		var gone, kept int
		if err := orgDB.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE org_id = 'gone'), count(*) FILTER (WHERE org_id = 'kept') FROM `+table).Scan(&gone, &kept); err != nil {
			t.Fatal(err)
		}
		if gone != 0 || kept == 0 {
			t.Errorf("%s: %d rows of the deleted org, %d of the other; want 0 and some", table, gone, kept)
		}
	}
	for _, f := range []string{archive, orphan} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s still there: %v", f, err)
		}
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("another org's object removed: %v", err)
	}
	if org, err := plat.GetOrganizationByID(ctx, "gone"); err != nil || org.Status != domain.OrgDeleted || org.Name != "" {
		t.Errorf("org after purge = %+v, %v; want a nameless deleted tombstone", org, err)
	}
	if ms, _ := plat.CountMembers(ctx, "gone", domain.MemberListFilter{}, 1); ms != 0 {
		t.Errorf("members left: %+v", ms)
	}
	if len(published) != 1 || published[0] != msg.TopicOrgDeleted("gone") {
		t.Errorf("published %v, want the org announced again", published)
	}

	// Purging again (a repeated event) finds the tombstone and does nothing.
	if err := p.Purge(ctx, "gone"); err != nil || len(published) != 1 {
		t.Errorf("second Purge = %v, published %v", err, published)
	}
}

type fakePlatform map[string]domain.OrgStatus

func (f fakePlatform) GetOrganizationByID(_ context.Context, id string) (domain.Organization, error) {
	return domain.Organization{ID: id, Status: f[id]}, nil
}

func (f fakePlatform) ListOrganizationIDsByStatus(_ context.Context, status domain.OrgStatus) ([]string, error) {
	var ids []string
	for id, s := range f {
		if s == status {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (f fakePlatform) FinishOrganizationDelete(context.Context, string, time.Time) error { return nil }

// Boot queues and wakes every org left marked deleting; a purged org leaves
// the queue, and the announcement made after its purge doesn't queue it again.
func TestLoadQueuesDeletingOrgs(t *testing.T) {
	ctx := t.Context()
	plat := fakePlatform{"left": domain.OrgDeleting, "live": domain.OrgActive, "done": domain.OrgDeleted}
	wake := memstate.NewWakeIndex()
	blobs := t.TempDir()
	// An object a purged org's stale upload URL wrote after a restart.
	stray := filepath.Join(blobs, "done", "chunks", "e1", "000001")
	if err := os.MkdirAll(filepath.Dir(stray), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stray, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := New(Deps{Platform: plat, Wake: wake, Clock: timex.System(), Blobs: fsblob.New(blobs, "", []byte("key"))})
	if err := p.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(blobs, "done")); !os.IsNotExist(err) {
		t.Fatalf("a purged org's objects survived boot: %v", err)
	}
	if ids, _, _ := wake.Claim(ctx, math.MaxInt64, 10); len(ids) != 1 || ids[0] != "left" {
		t.Fatalf("woken %v, want [left]", ids)
	}
	if purged, _ := p.PurgeIfPending(ctx, "live"); purged {
		t.Error("an active org was purged")
	}

	plat["left"] = domain.OrgDeleted // as if this purge had finished it
	if purged, err := p.PurgeIfPending(ctx, "left"); !purged || err != nil {
		t.Fatalf("PurgeIfPending(left) = %v, %v; want true, nil", purged, err)
	}
	_ = wake.Remove(ctx, "left") // as the worker does after a purge
	p.Deleted(ctx, "left")
	if purged, _ := p.PurgeIfPending(ctx, "left"); purged {
		t.Error("a purged org was queued again")
	}
	if ids, _, _ := wake.Claim(ctx, math.MaxInt64, 10); len(ids) != 0 {
		t.Errorf("woken %v after the purge's own announcement", ids)
	}
}
