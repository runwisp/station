package orgshandlers_test

import (
	"net/http"
	"testing"
)

func TestRolesCRUD(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")
	base := "/api/v1/orgs/" + orgID + "/roles"

	status, out := call(t, h, alice, "POST", base, map[string]any{"name": "Ops", "description": "on call", "permissions": []string{"tasks.read"}})
	role, _ := out["role"].(map[string]any)
	if status != http.StatusOK || role["name"] != "Ops" || role["orgId"] != orgID {
		t.Fatalf("create: status %d body %v", status, out)
	}
	id, _ := role["id"].(string)

	status, out = call(t, h, alice, "GET", base, nil)
	roles, _ := out["roles"].([]any)
	if status != http.StatusOK || len(roles) != 5 { // the 4 defaults + Ops
		t.Fatalf("list: status %d, %d roles", status, len(roles))
	}

	status, out = call(t, h, alice, "PATCH", base+"/"+id, map[string]any{"name": "Operators", "permissions": []string{"tasks.read", "runners.read"}})
	role, _ = out["role"].(map[string]any)
	if status != http.StatusOK || role["name"] != "Operators" {
		t.Fatalf("update: status %d body %v", status, out)
	}
	if perms, _ := role["permissions"].([]any); len(perms) != 2 {
		t.Errorf("updated permissions = %v", role["permissions"])
	}

	if status, _ := call(t, h, alice, "DELETE", base+"/"+id, nil); status != http.StatusNoContent {
		t.Fatalf("delete status = %d", status)
	}
	if status, _ := call(t, h, alice, "GET", base+"/"+id, nil); status != http.StatusNotFound {
		t.Errorf("get deleted role status = %d, want 404", status)
	}
}

func TestRolesValidation(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")
	base := "/api/v1/orgs/" + orgID + "/roles"

	for _, tc := range []struct {
		name string
		body map[string]any
		want int
	}{
		{"empty name", map[string]any{"name": "", "permissions": []string{}}, http.StatusUnprocessableEntity},
		{"unknown permission", map[string]any{"name": "X", "permissions": []string{"bogus.perm"}}, http.StatusBadRequest},
		{"duplicate name", map[string]any{"name": "Developer", "permissions": []string{}}, http.StatusConflict},
	} {
		if status, _ := call(t, h, alice, "POST", base, tc.body); status != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, status, tc.want)
		}
	}

	// Alice holds Owner: editing it is a self-edit.
	owner := roleID(t, h, orgID, "Owner")
	if status, _ := call(t, h, alice, "PATCH", base+"/"+owner, map[string]any{"name": "Boss", "permissions": []string{"*"}}); status != http.StatusConflict {
		t.Errorf("edit own role status = %d, want 409", status)
	}
	if status, _ := call(t, h, alice, "DELETE", base+"/"+owner, nil); status != http.StatusConflict {
		t.Errorf("delete assigned role status = %d, want 409", status)
	}
	if status, _ := call(t, h, alice, "DELETE", base+"/missing", nil); status != http.StatusNotFound {
		t.Errorf("delete missing role status = %d, want 404", status)
	}
}

func TestRolesPermissions(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")
	base := "/api/v1/orgs/" + orgID + "/roles"
	body := map[string]any{"name": "Ops", "permissions": []string{"tasks.read"}}

	reader := sessionClient(t, h, "u-reader", orgID, "members.read")
	if status, _ := call(t, h, reader, "GET", base, nil); status != http.StatusOK {
		t.Errorf("members.read list status = %d, want 200", status)
	}
	if status, _ := call(t, h, reader, "POST", base, body); status != http.StatusForbidden {
		t.Errorf("members.read create status = %d, want 403", status)
	}
	dev := roleID(t, h, orgID, "Developer")
	if status, _ := call(t, h, reader, "DELETE", base+"/"+dev, nil); status != http.StatusForbidden {
		t.Errorf("members.read delete status = %d, want 403", status)
	}

	// org.manage can't mint a role carrying permissions it doesn't hold.
	manager := sessionClient(t, h, "u-manager", orgID, "org.manage")
	if status, _ := call(t, h, manager, "POST", base, map[string]any{"name": "God", "permissions": []string{"*"}}); status != http.StatusForbidden {
		t.Errorf("escalating create status = %d, want 403", status)
	}
	if status, _ := call(t, h, manager, "PATCH", base+"/"+dev, map[string]any{"name": "Developer", "permissions": []string{}}); status != http.StatusForbidden {
		t.Errorf("edit role above caller status = %d, want 403", status)
	}

	if status, _ := call(t, h, http.DefaultClient, "GET", base, nil); status != http.StatusUnauthorized {
		t.Errorf("anonymous list status = %d, want 401", status)
	}
	other := sessionClient(t, h, "u-other", "other-org", "*")
	if status, _ := call(t, h, other, "GET", base, nil); status != http.StatusForbidden {
		t.Errorf("other-org list status = %d, want 403", status)
	}
}
