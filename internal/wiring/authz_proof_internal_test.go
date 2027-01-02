package wiring

import (
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/auth"
)

// The proof of sign-in the public inventory checks crosses from the verified principal to the
// API's: a token has none.
func TestToAPICarriesTheProof(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	p, err := toAPI(&auth.Principal{Subject: "user:ann", Kind: auth.KindUser, ACR: "mfa", AMR: []string{"otp"},
		AuthTime: at, IssuedAt: at.Add(time.Minute), ExpiresAt: at.Add(10 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if p.Proof.ACR != "mfa" || len(p.Proof.AMR) != 1 || !p.Proof.AuthTime.Equal(at) || !p.Proof.IssuedAt.Equal(at.Add(time.Minute)) || !p.Proof.ExpiresAt.Equal(at.Add(10*time.Minute)) {
		t.Errorf("proof = %+v", p.Proof)
	}
	tok, err := toAPI(&auth.Principal{Subject: "token:7", Kind: auth.KindToken, ACR: "mfa"})
	if err != nil || tok.Proof.ACR != "" {
		t.Errorf("a token carries a proof: %+v %v", tok.Proof, err)
	}
}
