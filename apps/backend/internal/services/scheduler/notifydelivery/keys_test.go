package notifydelivery

import "testing"

// TestNotifyKeyStrings pins the dedup key formats. Every writer and reader of a
// marker computes the key independently, so a format drift would make an
// in-flight redelivery miss its marker and let a duplicate notification slip
// through.
func TestNotifyKeyStrings(t *testing.T) {
	if got, want := notifyCoalesceKey("org1", "fp9"), "notify:coalesce:org1:fp9"; got != want {
		t.Errorf("notifyCoalesceKey got=%q want=%q", got, want)
	}
	if got, want := RunnerOfflineKey("org1", "r1"), "notify:runner-offline:org1:r1"; got != want {
		t.Errorf("RunnerOfflineKey got=%q want=%q", got, want)
	}
	if got, want := notifySentKey("org1", "exec7", "inapp"), "notify:sent:org1:exec7:inapp"; got != want {
		t.Errorf("notifySentKey got=%q want=%q", got, want)
	}
}
