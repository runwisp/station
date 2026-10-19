package runnertoken

import (
	"errors"
	"math/big"
)

// base62Alphabet matches @sindresorhus/base62: digits, then upper, then lower.
const base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var base62Index = func() [128]int {
	var t [128]int
	for i := range t {
		t[i] = -1
	}
	for i, c := range base62Alphabet {
		t[c] = i
	}
	return t
}()

// errInvalidBase62 is returned by base62DecodeBytes when the input contains a
// character outside the alphabet.
var errInvalidBase62 = errors.New("runnertoken: invalid base62 character")

// base62EncodeBytes interprets b as a big-endian integer and emits its base62
// representation. Mirrors @sindresorhus/base62's encodeBytes.
func base62EncodeBytes(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	n := new(big.Int).SetBytes(b)
	if n.Sign() == 0 {
		return string(base62Alphabet[0])
	}
	base := big.NewInt(62)
	mod := new(big.Int)
	out := make([]byte, 0, len(b)*2)
	for n.Sign() > 0 {
		n.QuoRem(n, base, mod)
		out = append(out, base62Alphabet[mod.Int64()])
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

// base62DecodeBytes parses s as a base62 number and returns the raw big-endian
// byte representation. Leading NUL bytes that may have existed in the original
// input are lost (matching the JS reference impl); callers know the prefix
// byte is non-zero (msgpack array marker), so this is acceptable.
func base62DecodeBytes(s string) ([]byte, error) {
	if len(s) == 0 {
		return nil, nil
	}
	n := new(big.Int)
	base := big.NewInt(62)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if int(c) >= len(base62Index) || base62Index[c] < 0 {
			return nil, errInvalidBase62
		}
		n.Mul(n, base)
		n.Add(n, big.NewInt(int64(base62Index[c])))
	}
	return n.Bytes(), nil
}
