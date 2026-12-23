package sse

import (
	"sync"
	"testing"
)

// A viewer leaving while events arrive must not panic the dispatcher with a
// send on its closed channel.
func TestFanoutCancelDuringDispatch(t *testing.T) {
	f := newFanout[int](1)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 20_000 {
				f.dispatch("k", i)
			}
		})
		wg.Go(func() {
			for range 20_000 {
				_, cancel := f.subscribe("k")
				cancel()
			}
		})
	}
	wg.Wait()
	if len(f.viewers) != 0 {
		t.Errorf("viewers left after every cancel: %d", len(f.viewers))
	}
}
