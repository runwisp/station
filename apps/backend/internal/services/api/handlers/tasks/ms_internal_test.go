package taskshandlers

import (
	"math"
	"testing"
	"time"
)

// A millisecond count too big for a Duration saturates, so it fails the
// retention range check instead of wrapping to something small.
func TestMsToDurationSaturates(t *testing.T) {
	for _, ms := range []int64{9_223_372_036_855, 18_446_744_073_710, math.MaxInt64} {
		if d := *msToDuration(&ms); d != math.MaxInt64 {
			t.Errorf("%d ms became %s", ms, d)
		}
	}
	one := int64(1500)
	if d := *msToDuration(&one); d != 1500*time.Millisecond {
		t.Errorf("1500 ms became %s", d)
	}
}
