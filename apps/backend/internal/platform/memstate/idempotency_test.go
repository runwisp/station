package memstate

import (
	"fmt"
	"testing"
)

// Past its entry or byte budget the store stops reserving and caching, so
// requests run undeduplicated instead of growing memory.
func TestIdempotencyStoreBudget(t *testing.T) {
	s := NewIdempotencyStore(nil)
	for i := range idemMaxEntries {
		if _, st := s.Begin(fmt.Sprint("u", i%40), fmt.Sprint(i)); st != BeginProceed {
			t.Fatalf("key %d: state %v", i, st)
		}
	}
	if _, st := s.Begin("fresh", "over"); st != BeginProceed {
		t.Fatalf("over budget: state %v, want proceed", st)
	}
	s.Finish("fresh", "over", IdempotencyResponse{StatusCode: 200}, true)
	if _, st := s.Begin("fresh", "over"); st != BeginProceed {
		t.Fatalf("an unreserved key was cached: state %v", st)
	}

	s = NewIdempotencyStore(nil)
	big := IdempotencyResponse{StatusCode: 200, Body: make([]byte, idemMaxBytes/2+1)}
	for _, k := range []string{"a", "b"} {
		s.Begin("u", k)
		s.Finish("u", k, big, true)
	}
	if _, st := s.Begin("u", "a"); st != BeginReplay {
		t.Fatalf("first response not cached: state %v", st)
	}
	if _, st := s.Begin("u", "b"); st != BeginProceed {
		t.Fatalf("response past the byte budget was cached: state %v", st)
	}
}

// One caller fills only its own share of the store, and its keys count
// against the byte budget like the responses do.
func TestIdempotencyStorePerScope(t *testing.T) {
	ok := IdempotencyResponse{StatusCode: 200}
	s := NewIdempotencyStore(nil)
	for i := range idemMaxPerScope + 1 {
		s.Begin("flood", fmt.Sprint(i))
		s.Finish("flood", fmt.Sprint(i), ok, true)
	}
	if _, st := s.Begin("flood", fmt.Sprint(idemMaxPerScope)); st != BeginProceed {
		t.Fatalf("a key past the caller's share was cached: state %v", st)
	}
	s.Begin("calm", "k")
	s.Finish("calm", "k", ok, true)
	if _, st := s.Begin("calm", "k"); st != BeginReplay {
		t.Fatalf("another caller's response not cached: state %v", st)
	}

	s = NewIdempotencyStore(nil)
	long := string(make([]byte, idemMaxBytes/2))
	for _, scope := range []string{"a", "b"} {
		s.Begin(scope, long)
		s.Finish(scope, long, ok, true)
	}
	if _, st := s.Begin("b", long); st != BeginProceed {
		t.Fatalf("keys past the byte budget were kept: state %v", st)
	}
}
