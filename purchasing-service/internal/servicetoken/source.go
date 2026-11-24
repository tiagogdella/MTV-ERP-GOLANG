package servicetoken

import (
	"context"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	authv1 "mtv-erp/purchasing-service/internal/pb/auth/v1"
)

// renewBefore: renova o token um pouco antes de vencer, para nenhuma chamada
// sair com token que expira no meio do caminho.
const renewBefore = 30 * time.Second

// TokenSource busca o token de serviço no auth-service (client credentials),
// guarda em memória e renova perto de vencer. Implementa credentials.PerRPCCredentials:
// o gRPC chama GetRequestMetadata em toda chamada e põe "authorization: Bearer ...".
type TokenSource struct {
	client   authv1.AuthServiceClient
	clientID string
	secret   string

	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

// NewTokenSource recebe um client do auth-service SEM estas credenciais (conexão
// própria) — senão pedir o token exigiria um token.
func NewTokenSource(client authv1.AuthServiceClient, clientID, secret string) *TokenSource {
	return &TokenSource{client: client, clientID: clientID, secret: secret}
}

func (s *TokenSource) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.token != "" && time.Until(s.expiresAt) > renewBefore {
		return s.token, nil
	}
	resp, err := s.client.IssueServiceToken(ctx, &authv1.IssueServiceTokenRequest{
		ClientId:     s.clientID,
		ClientSecret: s.secret,
	})
	if err != nil {
		return "", err
	}
	s.token = resp.AccessToken
	s.expiresAt = time.Now().Add(time.Duration(resp.ExpiresInSeconds) * time.Second)
	return s.token, nil
}

func (s *TokenSource) GetRequestMetadata(ctx context.Context, _ ...string) (map[string]string, error) {
	token, err := s.Token(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "não foi possível obter token de serviço: %v", status.Convert(err).Message())
	}
	return map[string]string{"authorization": "Bearer " + token}, nil
}

// RequireTransportSecurity: a rede interna ainda não tem TLS (limitação conhecida;
// próximo passo seria mTLS). O token continua impedindo chamada sem identidade.
func (s *TokenSource) RequireTransportSecurity() bool { return false }
