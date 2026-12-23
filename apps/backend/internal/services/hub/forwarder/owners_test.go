package forwarder

import (
	"strconv"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// One org fills only its own share of the owner map: another org's runs are
// still noted, and a dropped run frees its org's room.
func TestOwnersCappedPerOrg(t *testing.T) {
	f := newForwarder(newSender(nil), &pubrec.Publisher{})
	for i := range maxOrgOwners + 1 {
		f.noteOwner("flood", "r", "c1", strconv.Itoa(i))
	}
	if n := len(f.owners); n != maxOrgOwners {
		t.Fatalf("flood org holds %d entries, want %d", n, maxOrgOwners)
	}
	f.noteOwner("calm", "r", "c2", "e")
	if _, ok := f.owners[ownerKey{"calm", "r", "e"}]; !ok {
		t.Fatal("another org's run was not noted")
	}
	f.dropOwner("flood", "r", "0")
	f.noteOwner("flood", "r", "c1", "new")
	if _, ok := f.owners[ownerKey{"flood", "r", "new"}]; !ok {
		t.Fatal("a dropped run did not free its org's room")
	}
}
