package runnertoken

import "math/big"

// base62Alphabet matches @sindresorhus/base62: digits, then upper, then lower.
const base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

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
