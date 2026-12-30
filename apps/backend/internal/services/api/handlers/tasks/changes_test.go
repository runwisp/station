package taskshandlers_test

import (
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"
)

type changeList struct {
	Changes []struct {
		ID, Action string
		Fields     []string
		RunnerIDs  []string
	}
}

type changeDetail struct {
	Copies []struct {
		TaskID, RunnerID string
		Changed, Restore []struct {
			Field    string
			From, To any
		}
	}
}

// The history follows the task's own grants: a reader sees the copies they can
// read, a restore needs edit on every copy it names, and a trigger it brings
// back needs run on its target.
func TestTaskChangesPermissions(t *testing.T) {
	h := newHarness(t)
	for _, r := range []string{"r1", "r2"} {
		h.seedRunner("org-1", r)
	}
	admin := h.authedClient(t, "org-1", "*")
	tasks := h.srv.URL + "/api/v1/orgs/org-1/tasks"
	create := func(name string, extra map[string]any) []string {
		t.Helper()
		body := map[string]any{"runnerIds": []string{"r1", "r2"}, "name": name, "kind": "task", "script": testScript}
		for k, v := range extra {
			body[k] = v
		}
		var out struct {
			Tasks []struct {
				Task struct{ ID string }
			}
		}
		decode(t, do(t, admin, http.MethodPost, tasks, testutil.MustJSON(t, body)), &out)
		return []string{out.Tasks[0].Task.ID, out.Tasks[1].Task.ID}
	}
	// call answers the status and body, and decodes a 200 into out.
	call := func(c *http.Client, method, url, body string, out any) (int, string) {
		t.Helper()
		res := do(t, c, method, url, body)
		if res.StatusCode == http.StatusOK && out != nil {
			decode(t, res, out)
			return res.StatusCode, ""
		}
		msg, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return res.StatusCode, string(msg)
	}

	next := create("next", nil)
	ids := create("job", map[string]any{"triggers": []map[string]any{{"targetTaskId": next[0]}}, "retentionInterval": 60000, "autostart": true})
	edit := map[string]any{"runnerIds": []string{"r1", "r2"}, "triggers": []any{}, "autostart": false, "retentionInterval": 120000}
	if code, msg := call(admin, http.MethodPatch, tasks+"/"+ids[0]+"/runners", testutil.MustJSON(t, edit), nil); code != http.StatusOK {
		t.Fatalf("edit: %d %s", code, msg)
	}
	url := tasks + "/" + ids[0] + "/changes"

	var list changeList
	call(admin, http.MethodGet, url, "", &list)
	if len(list.Changes) != 1 || !slices.Equal(list.Changes[0].RunnerIDs, []string{"r1", "r2"}) ||
		!slices.Equal(list.Changes[0].Fields, []string{"autostart", "retentionInterval", "triggers"}) {
		t.Fatalf("admin's list = %+v, want one change on both runners", list)
	}
	one := url + "/" + list.Changes[0].ID
	// Who made a change is the audit log's to say, which is licensed.
	for _, u := range []string{url, one} {
		res := do(t, admin, http.MethodGet, u, "")
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if strings.Contains(strings.ToLower(string(body)), "actor") {
			t.Fatalf("%s names who made the change: %s", u, body)
		}
	}

	// Values read as the task's own API fields, off and unset ones included.
	var detail changeDetail
	call(admin, http.MethodGet, one, "", &detail)
	got := map[string][2]any{}
	for _, f := range detail.Copies[0].Changed {
		got[f.Field] = [2]any{f.From, f.To}
	}
	if len(detail.Copies) != 2 || !reflect.DeepEqual(got["autostart"], [2]any{true, false}) || !reflect.DeepEqual(got["retentionInterval"], [2]any{60000.0, 120000.0}) {
		t.Fatalf("detail = %+v", detail)
	}

	reader := h.authedClient(t, "org-1", "runners.[r1].tasks.read")
	list, detail = changeList{}, changeDetail{}
	call(reader, http.MethodGet, url, "", &list)
	call(reader, http.MethodGet, one, "", &detail)
	if len(list.Changes) != 1 || !slices.Equal(list.Changes[0].RunnerIDs, []string{"r1"}) || len(detail.Copies) != 1 || detail.Copies[0].RunnerID != "r1" {
		t.Fatalf("r1's reader sees %+v and %+v", list, detail)
	}
	if code, _ := call(reader, http.MethodGet, url+"?runnerId=r2", "", nil); code != http.StatusForbidden {
		t.Fatalf("asking for r2's: %d, want 403", code)
	}
	if code, _ := call(reader, http.MethodGet, tasks+"/"+ids[1]+"/changes", "", nil); code != http.StatusForbidden {
		t.Fatalf("r2's copy: %d, want 403", code)
	}

	both := testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r1", "r2"}})
	only1 := testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r1"}})
	if code, _ := call(reader, http.MethodPost, one+"/restore", only1, nil); code != http.StatusForbidden {
		t.Fatalf("reader restores: %d, want 403", code)
	}
	editor := h.authedClient(t, "org-1", "runners.[r1].tasks.read", "runners.[r1].tasks.manage.edit")
	if code, msg := call(editor, http.MethodPost, one+"/restore", both, nil); code != http.StatusForbidden || !strings.Contains(msg, "runner r2") {
		t.Fatalf("restore past the grant: %d %s, want 403 naming r2", code, msg)
	}
	if code, msg := call(editor, http.MethodPost, one+"/restore", only1, nil); code != http.StatusForbidden || !strings.Contains(msg, "trigger target") {
		t.Fatalf("restore of a trigger the editor can't run: %d %s", code, msg)
	}
	if code, msg := call(admin, http.MethodPost, one+"/restore", both, nil); code != http.StatusOK {
		t.Fatalf("admin restores: %d %s", code, msg)
	}
	call(admin, http.MethodGet, url, "", &list)
	if len(list.Changes) != 2 || list.Changes[0].Action != "restore" {
		t.Fatalf("after the restore: %+v", list)
	}
	if code, _ := call(admin, http.MethodGet, url+"/nope", "", nil); code != http.StatusNotFound {
		t.Fatalf("unknown change: %d, want 404", code)
	}
}
