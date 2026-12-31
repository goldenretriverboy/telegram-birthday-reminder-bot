package secrets

import (
	"bytes"
	"testing"
)

func TestEnvelope(t *testing.T) {
	var k Key
	plain := "test-only"
	a, e := k.Seal(1, plain)
	b, _ := k.Seal(1, plain)
	if e != nil || bytes.Equal(a, b) || bytes.Contains(a, []byte(plain)) {
		t.Fatal("bad ciphertext")
	}
	if got, e := k.Open(1, a); e != nil || got != plain {
		t.Fatal("roundtrip")
	}
	if _, e = k.Open(2, a); e == nil {
		t.Fatal("swapped chat")
	}
	a[len(a)-1] ^= 1
	if _, e = k.Open(1, a); e == nil {
		t.Fatal("tampering")
	}
}
