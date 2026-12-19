package pocketuni_test

import (
	"bytes"
	"testing"
	"time"

	pocketuni "github.com/onprs/PocketUni"
)

func TestSignerProducesValidXSign(t *testing.T) {
	fixedNow := time.Unix(1700000000, 0)
	signer := &pocketuni.Signer{
		Now:  func() time.Time { return fixedNow },
		Rand: bytes.NewReader(bytes.Repeat([]byte{3}, 256)),
	}
	sign, err := signer.Sign()
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	payload, err := pocketuni.DecryptSign(sign, nil)
	if err != nil {
		t.Fatalf("DecryptSign failed: %v", err)
	}
	if payload.Timestamp != "1700000000" || payload.Client != "web" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

func TestSignerUsesRandomIVAndEcho(t *testing.T) {
	signer := pocketuni.NewSigner()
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
	if _, err := pocketuni.DecryptSign(first, nil); err != nil {
		t.Fatalf("first signature invalid: %v", err)
	}
	if _, err := pocketuni.DecryptSign(second, nil); err != nil {
		t.Fatalf("second signature invalid: %v", err)
	}
}

func TestSignerRejectsBadKeyOrIV(t *testing.T) {
	signer := &pocketuni.Signer{Key: []byte{1, 2, 3}}
	if _, err := signer.Sign(); err == nil {
		t.Fatalf("expected invalid key length error")
	}
	if _, err := pocketuni.NewSigner().SignWithParams("0123456789abcdef", 1700000000, []byte{1, 2, 3}); err == nil {
		t.Fatalf("expected invalid iv length error")
	}
}
