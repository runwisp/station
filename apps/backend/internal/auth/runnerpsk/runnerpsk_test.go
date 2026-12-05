package runnerpsk

import (
	"crypto/mlkem"
	"crypto/mlkem/mlkemtest"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// vectorFile is the handshake's golden vector, shared with the station so
// both sides derive the same keys from the same frames.
const vectorFile = "../../protocol/daemon/testdata/vectors/auth.json"

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	must(t, err)
	return b
}

func TestVector(t *testing.T) {
	raw, err := os.ReadFile(vectorFile)
	must(t, err)
	var v map[string]string
	must(t, json.Unmarshal(raw, &v))

	token := v["token"]
	org, ok := TokenOrg(token)
	if !ok {
		t.Fatal("not ok")
	}
	eq(t, "org1", org)
	eq(t, v["tokenKey"], hex.EncodeToString(TokenKey(token)))

	// The KEM, from its seed and randomness, gives the vector's frames.
	dk, err := mlkem.NewDecapsulationKey768(unhex(t, v["mlkemSeed"]))
	must(t, err)
	shared, ct, err := mlkemtest.Encapsulate768(dk.EncapsulationKey(), unhex(t, v["encapsulationRandomness"]))
	must(t, err)
	eq(t, v["sharedSecret"], hex.EncodeToString(shared))
	var init, challenge struct {
		Data map[string]string `json:"data"`
	}
	must(t, json.Unmarshal([]byte(v["authInit"]), &init))
	must(t, json.Unmarshal([]byte(v["authChallenge"]), &challenge))
	eq(t, base64.StdEncoding.EncodeToString(dk.EncapsulationKey().Bytes()), init.Data["ek"])
	eq(t, TokenHash(token), init.Data["token"])
	eq(t, base64.StdEncoding.EncodeToString(ct), challenge.Data["ct"])

	th := TranscriptHash([]byte(v["authInit"]), []byte(v["authChallenge"]))
	eq(t, v["transcriptHash"], hex.EncodeToString(th))
	keys, err := SessionKeys(TokenKey(token), shared, th)
	must(t, err)
	eq(t, v["kMac"], hex.EncodeToString(keys.MAC))
	eq(t, v["kD2S"], hex.EncodeToString(keys.D2S))
	eq(t, v["kS2D"], hex.EncodeToString(keys.S2D))
	eq(t, v["proof"], base64.StdEncoding.EncodeToString(Proof(keys.MAC, th)))

	send, err := NewCounter(keys.D2S)
	must(t, err)
	eq(t, v["firstSealedD2S"], hex.EncodeToString(send.Seal([]byte(v["firstPlaintext"]))))
	recv, err := NewCounter(keys.D2S)
	must(t, err)
	plain, err := recv.Open(unhex(t, v["firstSealedD2S"]))
	must(t, err)
	eq(t, v["firstPlaintext"], string(plain))
}

// A frame opened out of counter order, or tampered with, fails.
func TestCounter_RejectsReplayAndTampering(t *testing.T) {
	key := make([]byte, 32)
	send, _ := NewCounter(key)
	first, second := send.Seal([]byte("one")), send.Seal([]byte("two"))

	recv, _ := NewCounter(key)
	_, err := recv.Open(second)
	fails(t, err, "frame 1 opened as frame 0")

	recv, _ = NewCounter(key)
	tampered := append([]byte{}, first...)
	tampered[0] ^= 1
	_, err = recv.Open(tampered)
	fails(t, err, "")

	recv, _ = NewCounter(key)
	got, err := recv.Open(first)
	must(t, err)
	eq(t, "one", string(got))
	_, err = recv.Open(first)
	fails(t, err, "replayed frame")
}

func TestTokenOrg(t *testing.T) {
	for token, want := range map[string]bool{
		"rwrun_o.r.s":       true,
		"rwrun_abc":         false, // minted before the handshake
		"rwrun_o.r.":        false,
		"rwrun_o.r.s.extra": false,
		"other_o.r.s":       false,
	} {
		_, ok := TokenOrg(token)
		eq(t, want, ok, token)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func eq(t *testing.T, want, got any, msg ...string) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Errorf("%v: want %v, got %v", msg, want, got)
	}
}

func fails(t *testing.T, err error, msg string) {
	t.Helper()
	if err == nil {
		t.Errorf("expected an error: %s", msg)
	}
}
