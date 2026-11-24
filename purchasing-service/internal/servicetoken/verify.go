// Package servicetoken autentica chamadas gRPC serviço → serviço (itens 9.1, 9.3 e 9.4).
//
// O auth-service emite um JWT curto por serviço (client credentials), assinado com
// Ed25519 (chave privada só no auth). Quem recebe a chamada verifica com a chave
// PÚBLICA — sem chamar o auth a cada requisição — e confere se o token tem o
// escopo exigido pelo método.
package servicetoken

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"mtv-erp/purchasing-service/internal/interceptors"
)

// TokenIssuer é o "iss" dos tokens de serviço.
const TokenIssuer = "mtv-erp-auth"

// Public marca um método que não exige token (ex.: o próprio IssueServiceToken).
const Public = ""

type Claims struct {
	Scope string `json:"scope"` // escopos separados por espaço, estilo OAuth2
	jwt.RegisteredClaims
}

func (c *Claims) HasScope(scope string) bool {
	for _, s := range strings.Fields(c.Scope) {
		if s == scope {
			return true
		}
	}
	return false
}

// ParsePublicKey lê a chave pública Ed25519 em base64 (32 bytes).
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("chave pública não é base64: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("chave pública Ed25519 deve ter %d bytes, tem %d", ed25519.PublicKeySize, len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

type Verifier struct {
	key ed25519.PublicKey
}

func NewVerifier(key ed25519.PublicKey) *Verifier {
	return &Verifier{key: key}
}

// Verify valida assinatura, algoritmo (só EdDSA — nunca o que o token diz),
// emissor e expiração.
func (v *Verifier) Verify(token string) (*Claims, error) {
	claims := &Claims{}
	_, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) {
		return v.key, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(TokenIssuer),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(5*time.Second),
	)
	if err != nil {
		return nil, err
	}
	if claims.Subject == "" {
		return nil, errors.New("token sem sub (identidade do serviço)")
	}
	return claims, nil
}

// UnaryServerInterceptor exige token de serviço válido e o escopo de cada método.
// Método fora do mapa é negado (padrão seguro: rota nova não fica aberta por esquecimento).
// Sem token ou token inválido → Unauthenticated (401); sem o escopo → PermissionDenied (403).
func UnaryServerInterceptor(v *Verifier, requiredScope map[string]string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if strings.HasPrefix(info.FullMethod, "/grpc.health.v1.Health/") {
			return handler(ctx, req)
		}

		scope, known := requiredScope[info.FullMethod]
		if !known {
			return nil, status.Errorf(codes.PermissionDenied, "método %s não está liberado para nenhum escopo", info.FullMethod)
		}
		if scope == Public {
			return handler(ctx, req)
		}

		token := bearerToken(ctx)
		if token == "" {
			return nil, status.Error(codes.Unauthenticated, "token de serviço ausente (metadata authorization)")
		}
		claims, err := v.Verify(token)
		if err != nil {
			return nil, status.Errorf(codes.Unauthenticated, "token de serviço inválido: %v", err)
		}
		interceptors.SetCaller(ctx, claims.Subject)
		if !claims.HasScope(scope) {
			return nil, status.Errorf(codes.PermissionDenied, "serviço %q não tem o escopo %q", claims.Subject, scope)
		}
		return handler(ctx, req)
	}
}

func bearerToken(ctx context.Context) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	values := md.Get("authorization")
	if len(values) == 0 {
		return ""
	}
	token, found := strings.CutPrefix(values[0], "Bearer ")
	if !found {
		return ""
	}
	return strings.TrimSpace(token)
}
