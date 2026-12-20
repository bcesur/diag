package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"
)

// fakeIssuer serves a Floci-like JWKS (kid, alg RS256, use sig) and returns a
// signer for claims. The signer overrides default claims; a nil value deletes one.
func fakeIssuer(t *testing.T) (string, func(map[string]any) string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := jwk.Import(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	pub.Set(jwk.KeyIDKey, "test-key")
	pub.Set(jwk.AlgorithmKey, jwa.RS256())
	pub.Set(jwk.KeyUsageKey, "sig")
	set := jwk.NewSet()
	set.AddKey(pub)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pool/.well-known/jwks.json" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(set)
	}))
	t.Cleanup(srv.Close)
	issuer := srv.URL + "/pool"

	return issuer, func(over map[string]any) string {
		return signWith(t, key, issuer, over)
	}
}

func signWith(t *testing.T, key *rsa.PrivateKey, issuer string, over map[string]any) string {
	t.Helper()
	claims := map[string]any{
		"iss": issuer, "aud": "test-client", "token_use": "id", "sub": "tech-1",
		"name": "Alice Technician", "email": "alice@workshop.test",
		"exp": time.Now().Add(time.Hour).Unix(),
	}
	for k, v := range over {
		if v == nil {
			delete(claims, k)
		} else {
			claims[k] = v
		}
	}
	tok := jwt.New()
	for k, v := range claims {
		if err := tok.Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	priv, err := jwk.Import(key)
	if err != nil {
		t.Fatal(err)
	}
	priv.Set(jwk.KeyIDKey, "test-key")
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256(), priv))
	if err != nil {
		t.Fatal(err)
	}
	return string(signed)
}

func newTestVerifier(t *testing.T, issuer string) *Verifier {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	v, err := NewVerifier(ctx, issuer, "test-client")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestValidIDToken(t *testing.T) {
	issuer, sign := fakeIssuer(t)
	got, err := newTestVerifier(t, issuer).Verify(context.Background(), sign(nil))
	if err != nil {
		t.Fatal(err)
	}
	if got.Subject != "tech-1" || got.Name != "Alice Technician" || !got.ExpiresAt.After(time.Now()) {
		t.Fatalf("got %+v, want Subject tech-1, Name Alice Technician, future ExpiresAt", got)
	}
}

func TestNameFallsBackToEmail(t *testing.T) {
	issuer, sign := fakeIssuer(t)
	got, err := newTestVerifier(t, issuer).Verify(context.Background(), sign(map[string]any{"name": nil}))
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "alice@workshop.test" {
		t.Fatalf("Name = %q, want the email", got.Name)
	}
}

func TestNameFallsBackToUsername(t *testing.T) {
	issuer, sign := fakeIssuer(t)
	got, err := newTestVerifier(t, issuer).Verify(context.Background(),
		sign(map[string]any{"name": nil, "email": nil, "cognito:username": "alice"}))
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "alice" {
		t.Fatalf("Name = %q, want alice", got.Name)
	}
}

// rejects asserts Verify fails for the given claim overrides, with an error matching check.
func rejects(t *testing.T, over map[string]any, check func(error) bool) {
	t.Helper()
	issuer, sign := fakeIssuer(t)
	got, err := newTestVerifier(t, issuer).Verify(context.Background(), sign(over))
	if err == nil {
		t.Fatalf("accepted: %+v", got)
	}
	if !check(err) {
		t.Fatalf("rejected for the wrong reason: %v", err)
	}
}

func TestExpiredTokenRejected(t *testing.T) {
	rejects(t, map[string]any{"exp": time.Now().Add(-time.Minute).Unix()},
		func(err error) bool { return errors.Is(err, jwt.TokenExpiredError()) })
}

func TestMissingExpRejected(t *testing.T) {
	rejects(t, map[string]any{"exp": nil},
		func(err error) bool { return strings.Contains(err.Error(), "exp") })
}

func TestWrongAudienceRejected(t *testing.T) {
	rejects(t, map[string]any{"aud": "other-client"},
		func(err error) bool { return errors.Is(err, jwt.InvalidAudienceError()) })
}

func TestAccessTokenRejected(t *testing.T) {
	rejects(t, map[string]any{"token_use": "access"},
		func(err error) bool { return strings.Contains(err.Error(), "token_use") })
}

func TestOtherIssuerRejected(t *testing.T) {
	rejects(t, map[string]any{"iss": "http://evil.test/pool"},
		func(err error) bool { return errors.Is(err, jwt.InvalidIssuerError()) })
}

func TestForeignKeyRejected(t *testing.T) {
	issuer, _ := fakeIssuer(t)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	_, err = newTestVerifier(t, issuer).Verify(context.Background(), signWith(t, other, issuer, nil))
	if err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("want a signature error, got %v", err)
	}
}

func TestGarbageRejected(t *testing.T) {
	issuer, _ := fakeIssuer(t)
	if _, err := newTestVerifier(t, issuer).Verify(context.Background(), "not-a-token"); err == nil {
		t.Fatal("accepted garbage")
	}
}
