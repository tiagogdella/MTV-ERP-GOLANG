package servicetoken

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func newKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	return pub, priv
}

func sign(t *testing.T, priv ed25519.PrivateKey, mutate func(*Claims)) string {
	t.Helper()
	claims := Claims{
		Scope: "catalog:read",
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    TokenIssuer,
			Subject:   "purchasing-service",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(5 * time.Minute)),
		},
	}
	if mutate != nil {
		mutate(&claims)
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(priv)
	require.NoError(t, err)
	return token
}

func TestVerify_AcceptsValidToken(t *testing.T) {
	pub, priv := newKeys(t)

	claims, err := NewVerifier(pub).Verify(sign(t, priv, nil))

	require.NoError(t, err)
	assert.Equal(t, "purchasing-service", claims.Subject)
	assert.True(t, claims.HasScope("catalog:read"))
	assert.False(t, claims.HasScope("catalog:write"))
}

func TestVerify_RejectsInvalidTokens(t *testing.T) {
	pub, priv := newKeys(t)
	_, otherPriv := newKeys(t)

	none, err := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{"iss": TokenIssuer, "sub": "x", "exp": time.Now().Add(time.Hour).Unix()}).
		SignedString(jwt.UnsafeAllowNoneSignatureType)
	require.NoError(t, err)
	hmac, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"iss": TokenIssuer, "sub": "x", "exp": time.Now().Add(time.Hour).Unix()}).
		SignedString([]byte(pub)) // ataque clássico: usar a chave PÚBLICA como segredo HMAC
	require.NoError(t, err)

	cases := []struct {
		name  string
		token string
	}{
		{"alg none", none},
		{"HS256 com a chave pública como segredo", hmac},
		{"assinado por outra chave", sign(t, otherPriv, nil)},
		{"expirado", sign(t, priv, func(c *Claims) { c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute)) })},
		{"sem expiração", sign(t, priv, func(c *Claims) { c.ExpiresAt = nil })},
		{"emissor errado", sign(t, priv, func(c *Claims) { c.Issuer = "outro" })},
		{"sem identidade (sub)", sign(t, priv, func(c *Claims) { c.Subject = "" })},
		{"lixo", "nao.e.jwt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewVerifier(pub).Verify(tc.token)
			assert.Error(t, err)
		})
	}
}

func TestParsePublicKey(t *testing.T) {
	pub, _ := newKeys(t)

	got, err := ParsePublicKey(base64.StdEncoding.EncodeToString(pub))
	require.NoError(t, err)
	assert.Equal(t, pub, got)

	_, err = ParsePublicKey("curta")
	assert.Error(t, err)
}

func callInterceptor(t *testing.T, interceptor grpc.UnaryServerInterceptor, method, authorization string) error {
	t.Helper()
	ctx := context.Background()
	if authorization != "" {
		ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", authorization))
	}
	_, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{FullMethod: method}, func(ctx context.Context, req any) (any, error) {
		return "ok", nil
	})
	return err
}

func TestUnaryServerInterceptor(t *testing.T) {
	pub, priv := newKeys(t)
	interceptor := UnaryServerInterceptor(NewVerifier(pub), map[string]string{
		"/svc/Read":   "catalog:read",
		"/svc/Write":  "catalog:write",
		"/svc/Public": Public,
	})
	token := "Bearer " + sign(t, priv, nil) // escopo: catalog:read

	cases := []struct {
		name          string
		method        string
		authorization string
		want          codes.Code
	}{
		{"token válido com o escopo", "/svc/Read", token, codes.OK},
		{"sem token → 401", "/svc/Read", "", codes.Unauthenticated},
		{"token inválido → 401", "/svc/Read", "Bearer nao.e.jwt", codes.Unauthenticated},
		{"sem prefixo Bearer → 401", "/svc/Read", sign(t, priv, nil), codes.Unauthenticated},
		{"token válido sem o escopo → 403", "/svc/Write", token, codes.PermissionDenied},
		{"método fora do mapa é negado", "/svc/Novo", token, codes.PermissionDenied},
		{"método público não exige token", "/svc/Public", "", codes.OK},
		{"health check não exige token", "/grpc.health.v1.Health/Check", "", codes.OK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := callInterceptor(t, interceptor, tc.method, tc.authorization)
			assert.Equal(t, tc.want, status.Code(err))
		})
	}
}
