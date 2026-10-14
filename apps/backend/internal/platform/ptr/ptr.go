// Package ptr converts between optional (pointer) and plain values. Taking a
// value's address needs no helper: use new(v).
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
