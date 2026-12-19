package pocketuni

import (
	"bytes"
	"testing"
	"time"
)

func TestSignerProducesValidXSign(t *testing.T) {
	fixedNow := time.Unix(1700000000, 0)
	signer := &Signer{
		Now:  func() time.Time { return fixedNow },
		Rand: bytes.NewReader(bytes.Repeat([]byte{3}, 256)),
	}
	sign, err := signer.Sign()
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	if err := verifyMockSign(sign, fixedNow); err != nil {
		t.Fatalf("sign verification failed: %v", err)
	}
}

func TestSignerUsesRandomIVAndEcho(t *testing.T) {
	signer := NewSigner()
	now := time.Now()
	first, err := signer.Sign()
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	second, err := signer.Sign()
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	if first == second {
		t.Fatalf("two signatures should differ")
	}
	if err := verifyMockSign(first, now); err != nil {
		t.Fatalf("first signature invalid: %v", err)
	}
	if err := verifyMockSign(second, now); err != nil {
		t.Fatalf("second signature invalid: %v", err)
	}
}

func TestSignerRejectsBadKey(t *testing.T) {
	signer := &Signer{Key: []byte{1, 2, 3}}
	if _, err := signer.Sign(); err == nil {
		t.Fatalf("expected invalid key length error")
	}
}
