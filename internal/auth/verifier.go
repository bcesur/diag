// Package auth verifies Cognito ID tokens.
package auth

import (
	"context"
	"fmt"
	"time"

	"github.com/lestrrat-go/httprc/v3"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"
)

// Technician is the signed-in user behind a verified ID token.
type Technician struct {
	Subject   string
	Name      string
	ExpiresAt time.Time
}

// Verifier checks Cognito ID tokens against the pool's cached JWKS.
type Verifier struct {
	keys     jwk.Set
	issuer   string
	clientID string
}

// NewVerifier fetches the pool's JWKS once and keeps it refreshed until ctx ends.
func NewVerifier(ctx context.Context, issuer, clientID string) (*Verifier, error) {
	cache, err := jwk.NewCache(ctx, httprc.NewClient())
	if err != nil {
		return nil, err
	}
	url := issuer + "/.well-known/jwks.json"
	if err := cache.Register(ctx, url); err != nil {
		return nil, fmt.Errorf("fetch JWKS %s: %w", url, err)
	}
	keys, err := cache.CachedSet(url)
	if err != nil {
		return nil, err
	}
	return &Verifier{keys: keys, issuer: issuer, clientID: clientID}, nil
}

// Verify accepts only a valid, unexpired ID token for this pool and client.
func (v *Verifier) Verify(ctx context.Context, idToken string) (Technician, error) {
	tok, err := jwt.Parse([]byte(idToken),
		jwt.WithKeySet(v.keys),
		jwt.WithIssuer(v.issuer),
		jwt.WithAudience(v.clientID),
		jwt.WithClaimValue("token_use", "id"),
		jwt.WithRequiredClaim("exp"),
		jwt.WithValidate(true),
		jwt.WithContext(ctx),
	)
	if err != nil {
		return Technician{}, fmt.Errorf("invalid token: %w", err)
	}
	sub, _ := tok.Subject()
	if sub == "" {
		return Technician{}, fmt.Errorf("invalid token: no sub")
	}
	exp, _ := tok.Expiration()
	t := Technician{Subject: sub, ExpiresAt: exp}
	for _, claim := range []string{"name", "email", "cognito:username"} {
		var s string
		if tok.Get(claim, &s) == nil && s != "" {
			t.Name = s
			break
		}
	}
	return t, nil
}
