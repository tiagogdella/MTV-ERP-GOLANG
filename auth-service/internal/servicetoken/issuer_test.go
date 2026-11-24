package servicetoken

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newIssuer(t *testing.T) *Issuer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	return NewIssuer(priv, map[string]string{"purchasing-service": "segredo-purchasing"}, 5*time.Minute)
}

func TestIssue_TokenCarriesIdentityAndScopes(t *testing.T) {
	issuer := newIssuer(t)

	token, ttl, err := issuer.Issue("purchasing-service", "segredo-purchasing")
	require.NoError(t, err)
	assert.Equal(t, 5*time.Minute, ttl)

	claims, err := NewVerifier(issuer.PublicKey()).Verify(token)
	require.NoError(t, err)
	assert.Equal(t, "purchasing-service", claims.Subject)
	assert.True(t, claims.HasScope("catalog:read"))
	assert.False(t, claims.HasScope("catalog:write"), "menor privilégio: purchasing só lê o catálogo")
	assert.NotEmpty(t, claims.ID)
}

func TestIssue_RejectsBadCredentials(t *testing.T) {
	issuer := newIssuer(t)

	_, _, err := issuer.Issue("purchasing-service", "senha-errada")
	assert.ErrorIs(t, err, ErrInvalidClient)

	_, _, err = issuer.Issue("servico-desconhecido", "segredo-purchasing")
	assert.ErrorIs(t, err, ErrInvalidClient)
}

func TestParseClients(t *testing.T) {
	secrets, err := ParseClients(" api-gateway=a1 , purchasing-service=b2 ")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"api-gateway": "a1", "purchasing-service": "b2"}, secrets)

	for _, bad := range []string{"", "api-gateway", "api-gateway=", "intruso=x"} {
		_, err := ParseClients(bad)
		assert.Error(t, err, "%q deveria ser recusado", bad)
	}
}

func TestParsePrivateKey(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	_, err := rand.Read(seed)
	require.NoError(t, err)

	key, err := ParsePrivateKey(base64.StdEncoding.EncodeToString(seed))
	require.NoError(t, err)
	assert.Equal(t, ed25519.NewKeyFromSeed(seed), key)

	_, err = ParsePrivateKey(base64.StdEncoding.EncodeToString([]byte("curta")))
	assert.Error(t, err)
}
