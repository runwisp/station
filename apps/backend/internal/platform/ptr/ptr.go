// Package ptr converts between optional (pointer) and plain values. Taking a
// value's address needs no helper: use new(v). OrEmpty does the same for
// slices, whose nil is JSON null.
package ptr

// Deref is *p, or T's zero value when p is nil.
func Deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// NilIfZero is &v, or nil when v is T's zero value ("" for a string).
func NilIfZero[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

// Map is a pointer to f(*p), or nil when p is nil.
func Map[A, B any](p *A, f func(A) B) *B {
	if p == nil {
		return nil
	}
	return new(f(*p))
}

// Equal reports whether a and b are both nil or point at equal values.
func Equal[T comparable](a, b *T) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// Set overwrites *dst with *src, when src is supplied.
func Set[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

// OrEmpty is s, or an empty slice when s is nil: an API client gets [] where
// it expects an array, never null.
func OrEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
