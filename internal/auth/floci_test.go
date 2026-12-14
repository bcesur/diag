//go:build floci

package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestFlociIDToken(t *testing.T) {
	issuer, clientID, endpoint := os.Getenv("COGNITO_ISSUER"), os.Getenv("COGNITO_CLIENT_ID"), os.Getenv("AWS_ENDPOINT_URL")
	if issuer == "" || clientID == "" || endpoint == "" {
		t.Fatal("source .env first: COGNITO_ISSUER, COGNITO_CLIENT_ID, AWS_ENDPOINT_URL")
	}
	body, _ := json.Marshal(map[string]any{
		"AuthFlow": "USER_PASSWORD_AUTH", "ClientId": clientID,
		"AuthParameters": map[string]string{"USERNAME": "alice", "PASSWORD": "Diag-Test-2026!"},
	})
	req, _ := http.NewRequest("POST", strings.TrimSuffix(endpoint, "/")+"/", strings.NewReader(string(body)))
	req.Header.Set("X-Amz-Target", "AWSCognitoIdentityProviderService.InitiateAuth")
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		AuthenticationResult struct{ IdToken string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.AuthenticationResult.IdToken == "" {
		t.Fatalf("sign-in failed: status %d, err %v", resp.StatusCode, err)
	}

	v, err := NewVerifier(context.Background(), issuer, clientID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.Verify(context.Background(), out.AuthenticationResult.IdToken)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Alice Technician" {
		t.Fatalf("Name = %q, want Alice Technician", got.Name)
	}
}
