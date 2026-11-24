package servicetoken

import (
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// ClientScopes é a política de acesso entre serviços (item 9.4), versionada no
// código: cada serviço só recebe os escopos de que precisa (menor privilégio).
// Os SEGREDOS de cada cliente vêm de env (SERVICE_CLIENTS), nunca daqui.
var ClientScopes = map[string][]string{
	"api-gateway": {
		"auth:login", "auth:users:write",
		"catalog:read", "catalog:write",
		"inventory:read",
		"purchasing:write",
	},
	"purchasing-service": {"catalog:read"},
}

var ErrInvalidClient = errors.New("client_id ou client_secret inválido")

type Issuer struct {
	key     ed25519.PrivateKey
	secrets map[string]string
	ttl     time.Duration
}

// ParsePrivateKey lê a seed Ed25519 em base64 (32 bytes).
func ParsePrivateKey(b64 string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("chave privada não é base64: %w", err)
	}
	if len(raw) != ed25519.SeedSize {
		return nil, fmt.Errorf("seed Ed25519 deve ter %d bytes, tem %d", ed25519.SeedSize, len(raw))
	}
	return ed25519.NewKeyFromSeed(raw), nil
}

// ParseClients lê "id=segredo,id2=segredo2". Todo cliente precisa existir em
// ClientScopes e ter segredo não vazio.
func ParseClients(env string) (map[string]string, error) {
	secrets := map[string]string{}
	for _, pair := range strings.Split(env, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		id, secret, ok := strings.Cut(pair, "=")
		id, secret = strings.TrimSpace(id), strings.TrimSpace(secret)
		if !ok || id == "" || secret == "" {
			return nil, fmt.Errorf("SERVICE_CLIENTS: item %q inválido, use id=segredo", pair)
		}
		if _, known := ClientScopes[id]; !known {
			return nil, fmt.Errorf("SERVICE_CLIENTS: cliente %q sem escopos definidos em ClientScopes", id)
		}
		secrets[id] = secret
	}
	if len(secrets) == 0 {
		return nil, errors.New("SERVICE_CLIENTS vazio")
	}
	return secrets, nil
}

func NewIssuer(key ed25519.PrivateKey, secrets map[string]string, ttl time.Duration) *Issuer {
	return &Issuer{key: key, secrets: secrets, ttl: ttl}
}

func (i *Issuer) PublicKey() ed25519.PublicKey {
	return i.key.Public().(ed25519.PublicKey)
}

// Issue confere as credenciais (comparação em tempo constante) e devolve um JWT
// EdDSA com sub = serviço, scope = escopos dele, validade curta.
func (i *Issuer) Issue(clientID, secret string) (string, time.Duration, error) {
	expected, ok := i.secrets[clientID]
	if !ok || subtle.ConstantTimeCompare([]byte(expected), []byte(secret)) != 1 {
		return "", 0, ErrInvalidClient
	}
	now := time.Now()
	claims := Claims{
		Scope: strings.Join(ClientScopes[clientID], " "),
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    TokenIssuer,
			Subject:   clientID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(i.ttl)),
			ID:        uuid.NewString(),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(i.key)
	if err != nil {
		return "", 0, fmt.Errorf("assinar token de serviço: %w", err)
	}
	return token, i.ttl, nil
}
