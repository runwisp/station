package sse

import "sync"

// fanout demultiplexes one inbound feed of T to many per-key viewer
// channels. It is the shared core of every SSE broker:
// each broker owns its subscription and event decoding, then calls
// dispatch to hand the decoded event to whichever viewers watch its key
// (executionID for logs, orgID for inbox/service-status).
//
// Lost frames are tolerable across all SSE brokers: every stream has a persisted
// fallback (log-archive storage, the notifications table, the registry snapshot) that
// the viewer re-fetches on demand, so a full viewer buffer drops rather than
// blocks.
type fanout[T any] struct {
	bufSize int

	mu      sync.Mutex
	viewers map[string][]chan T // key → channels
}

func newFanout[T any](bufSize int) *fanout[T] {
	return &fanout[T]{
		bufSize: bufSize,
		viewers: make(map[string][]chan T),
	}
}

// dispatch delivers ev to every viewer registered for key, dropping on any full
// buffer (the viewer re-fetches gaps on demand).
func (f *fanout[T]) dispatch(key string, ev T) {
	f.mu.Lock()
	chs := f.viewers[key]
	dup := make([]chan T, len(chs))
	copy(dup, chs)
	f.mu.Unlock()

	for _, ch := range dup {
		select {
		case ch <- ev:
		default:
			// Viewer is too slow; drop. The stream re-fetches on demand.
		}
	}
}

// subscribe registers a viewer for key. The returned channel is buffered;
// callers must drain promptly (dispatch drops on a full buffer). Call the
// returned cancel func to detach when the viewer leaves; it is idempotent.
func (f *fanout[T]) subscribe(key string) (<-chan T, func()) {
	ch := make(chan T, f.bufSize)
	f.mu.Lock()
	f.viewers[key] = append(f.viewers[key], ch)
	f.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			chs := f.viewers[key]
			for i, c := range chs {
				if c == ch {
					chs = append(chs[:i], chs[i+1:]...)
					break
				}
			}
			if len(chs) == 0 {
				delete(f.viewers, key)
			} else {
				f.viewers[key] = chs
			}
			close(ch)
		})
	}
	return ch, cancel
}
