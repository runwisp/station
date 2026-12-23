package httpx

// MapSlice is in with f applied to each element; never nil, so it marshals
// as a JSON array.
func MapSlice[T, U any](in []T, f func(T) U) []U {
	out := make([]U, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}
