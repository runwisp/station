package schedulerapp

import "testing"

// One org's inventory checks stop at maxOrgInventories in flight, without
// taking slots from another org, and free up as they finish.
func TestInventorySlotsPerOrg(t *testing.T) {
	s := &orgSlots{max: maxOrgInventories}
	for range maxOrgInventories {
		if !s.take("a") {
			t.Fatal("slot refused under the cap")
		}
	}
	if s.take("a") {
		t.Fatal("slot granted past the cap")
	}
	if !s.take("b") {
		t.Fatal("another org was refused")
	}
	s.give("a")
	if !s.take("a") {
		t.Fatal("a returned slot was not reusable")
	}
}
