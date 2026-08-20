// Package security contains the replaceable remote authentication boundary.
package security

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/lestrrat-go/httprc/v3"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
)

// OAuthConfig defines the claims accepted by the MCP resource server.
type OAuthConfig struct {
	Issuer, Audience, JWKSURL string
	ClockSkew                 time.Duration
}

// JWTVerifier verifies signed OAuth access tokens using a rotating cached JWKS.
// Authorization-server and user-login behavior remain outside this service.
type JWTVerifier struct {
	config OAuthConfig
	cache  *jwk.Cache
	keys   jwk.Set
}

func NewJWTVerifier(ctx context.Context, config OAuthConfig, client *http.Client) (*JWTVerifier, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cache, err := jwk.NewCache(ctx, httprc.NewClient())
	if err != nil {
		return nil, fmt.Errorf("initialize JWKS cache: %w", err)
	}
	options := []jwk.RegisterOption{jwk.WithMaxFetchBodySize(1 << 20), jwk.WithMaxKeys(32), jwk.WithStrictKeySetParsing(true)}
	if client != nil {
		options = append(options, jwk.WithHTTPClient(client))
	}
	if err := cache.Register(ctx, config.JWKSURL, options...); err != nil {
		_ = cache.Shutdown(context.Background())
		return nil, fmt.Errorf("load authorization-server JWKS: %w", err)
	}
	keys, err := cache.CachedSet(config.JWKSURL)
	if err != nil {
		_ = cache.Shutdown(context.Background())
		return nil, fmt.Errorf("open authorization-server JWKS: %w", err)
	}
	return &JWTVerifier{config: config, cache: cache, keys: keys}, nil
}

func (v *JWTVerifier) Verify(_ context.Context, encoded string, _ *http.Request) (*mcpauth.TokenInfo, error) {
	token, err := jwt.Parse([]byte(encoded),
		jwt.WithKeySet(v.keys),
		jwt.WithIssuer(v.config.Issuer),
		jwt.WithAudience(v.config.Audience),
		jwt.WithAcceptableSkew(v.config.ClockSkew),
		jwt.WithRequiredClaim(jwt.ExpirationKey),
		jwt.WithRequiredClaim(jwt.SubjectKey),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: access token rejected", mcpauth.ErrInvalidToken)
	}
	expiration, ok := token.Expiration()
	if !ok {
		return nil, fmt.Errorf("%w: access token missing expiration", mcpauth.ErrInvalidToken)
	}
	subject, ok := token.Subject()
	if !ok || strings.TrimSpace(subject) == "" {
		return nil, fmt.Errorf("%w: access token missing subject", mcpauth.ErrInvalidToken)
	}
	return &mcpauth.TokenInfo{Expiration: expiration, UserID: subject, Scopes: tokenScopes(token)}, nil
}

func (v *JWTVerifier) Close(ctx context.Context) error {
	if v == nil || v.cache == nil {
		return nil
	}
	return v.cache.Shutdown(ctx)
}

func tokenScopes(token jwt.Token) []string {
	var scopes []string
	for _, claim := range []string{"scope", "scp"} {
		var value any
		if err := token.Get(claim, &value); err != nil {
			continue
		}
		switch value := value.(type) {
		case string:
			scopes = append(scopes, strings.Fields(value)...)
		case []string:
			scopes = append(scopes, value...)
		case []any:
			for _, item := range value {
				if text, ok := item.(string); ok {
					scopes = append(scopes, text)
				}
			}
		}
	}
	return compact(scopes)
}

func compact(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		found := false
		for _, existing := range out {
			if existing == value {
				found = true
				break
			}
		}
		if !found {
			out = append(out, value)
		}
	}
	return out
}
