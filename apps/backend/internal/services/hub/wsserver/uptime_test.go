package wsserver

import "testing"

func TestFormatUptime(t *testing.T) {
	for ms, want := range map[int64]string{
		42_000:                                 "42s",
		180_000:                                "3m",
		2*3_600_000 + 5*60_000:                 "2h 5m",
		4*86_400_000 + 3*3_600_000 + 59*60_000: "4d 3h",
	} {
		if got := formatUptime(ms); got != want {
			t.Errorf("formatUptime(%d) = %q, want %q", ms, got, want)
		}
	}
}
