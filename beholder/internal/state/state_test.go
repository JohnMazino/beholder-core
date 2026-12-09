// SPDX-License-Identifier: MIT

package state

import (
	"testing"
	"time"
)

func TestTokens(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open state: %v", err)
	}

	if store.ValidateToken("") {
		t.Fatal("empty token must not validate")
	}

	token, err := store.AddToken("phone")
	if err != nil {
		t.Fatalf("add token: %v", err)
	}
	if token.Token == "" || token.ID == "" {
		t.Fatal("token or ID is empty")
	}
	if !store.ValidateToken(token.Token) {
		t.Fatal("issued token does not validate")
	}
	if store.ValidateToken("wrong") {
		t.Fatal("wrong token validated")
	}
	if err := store.RevokeToken(token.ID); err != nil {
		t.Fatalf("revoke token: %v", err)
	}
	if store.ValidateToken(token.Token) {
		t.Fatal("revoked token still validates")
	}

	expiring, err := store.AddTokenWithTTL("tablet", time.Millisecond)
	if err != nil {
		t.Fatalf("add expiring token: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if store.ValidateToken(expiring.Token) {
		t.Fatal("expired token validated")
	}

	if err := store.RevokeAllTokens(); err != nil {
		t.Fatalf("revoke tokens: %v", err)
	}
	if store.ValidateToken(token.Token) {
		t.Fatal("revoked token still validates")
	}
}

func TestValidateTokenInfo(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open state: %v", err)
	}

	token, err := store.AddTokenWithTTL("phone", time.Hour)
	if err != nil {
		t.Fatalf("add token: %v", err)
	}
	info, ok := store.ValidateTokenInfo(token.Token)
	if !ok {
		t.Fatal("issued token does not validate")
	}
	if info.ID != token.ID || info.Device != "phone" {
		t.Fatalf("unexpected token info: %+v", info)
	}
	if info.ExpiresAt == nil {
		t.Fatal("expected an expiry time")
	}

	expired, err := store.AddTokenWithTTL("tablet", time.Millisecond)
	if err != nil {
		t.Fatalf("add expiring token: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, ok := store.ValidateTokenInfo(expired.Token); ok {
		t.Fatal("expired token validated")
	}
}

func TestCertificateCoverageAndRegeneration(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open state: %v", err)
	}

	_, _, first, err := store.EnsureCert("", "beholder-test.local")
	if err != nil {
		t.Fatalf("ensure cert: %v", err)
	}
	if !store.CertCovers("beholder-test.local") {
		t.Fatal("certificate does not cover mDNS host")
	}
	if store.CertCovers("example.com") {
		t.Fatal("certificate unexpectedly covers example.com")
	}

	details, err := store.CertDetails()
	if err != nil {
		t.Fatalf("cert details: %v", err)
	}
	if details.Fingerprint == "" {
		t.Fatal("empty fingerprint")
	}

	_, _, second, err := store.RegenerateCert("example.com", "beholder-test.local")
	if err != nil {
		t.Fatalf("regenerate cert: %v", err)
	}
	if second == first {
		t.Fatal("fingerprint did not change after regeneration")
	}
	if !store.CertCovers("example.com") {
		t.Fatal("regenerated certificate does not cover example.com")
	}
}

func TestServerIdentityIsStable(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open state: %v", err)
	}

	first, err := store.LoadOrCreateServer("host-a")
	if err != nil {
		t.Fatalf("create server: %v", err)
	}
	second, err := store.LoadOrCreateServer("host-a")
	if err != nil {
		t.Fatalf("load server: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("server id changed: %q != %q", first.ID, second.ID)
	}
}
