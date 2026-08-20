package security

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	jwtv5 "github.com/golang-jwt/jwt/v5"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
)

func TestJWTVerifierClaimsSignatureAndScopes(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	kid := "test-key"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{
			"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes()),
		}}})
	}))
	defer server.Close()

	verifier, err := NewJWTVerifier(context.Background(), OAuthConfig{
		Issuer: "https://issuer.example", Audience: "https://mcp.example/mcp", JWKSURL: server.URL,
	}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	defer verifier.Close(context.Background())

	now := time.Now()
	claims := jwtv5.MapClaims{"iss": "https://issuer.example", "aud": "https://mcp.example/mcp", "sub": "user-1", "exp": now.Add(time.Hour).Unix(), "nbf": now.Add(-time.Minute).Unix(), "scope": "mcp extra"}
	token := jwtv5.NewWithClaims(jwtv5.SigningMethodRS256, claims)
	token.Header["kid"] = kid
	encoded, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	info, err := verifier.Verify(context.Background(), encoded, nil)
	if err != nil {
		t.Fatal(err)
	}
	if info.UserID != "user-1" || len(info.Scopes) != 2 || info.Scopes[0] != "mcp" {
		t.Fatalf("unexpected token info: %+v", info)
	}

	claims["aud"] = "https://other.example/mcp"
	bad := jwtv5.NewWithClaims(jwtv5.SigningMethodRS256, claims)
	bad.Header["kid"] = kid
	encoded, err = bad.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(context.Background(), encoded, nil); !errors.Is(err, mcpauth.ErrInvalidToken) {
		t.Fatalf("wrong audience error = %v", err)
	}
}
