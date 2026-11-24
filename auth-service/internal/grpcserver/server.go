package grpcserver

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"mtv-erp/auth-service/internal/auth"
	authpb "mtv-erp/auth-service/internal/authpb/auth/v1"
	"mtv-erp/auth-service/internal/db"
	"mtv-erp/auth-service/internal/servicetoken"
)

type Server struct {
	authpb.UnimplementedAuthServiceServer
	repo      *db.UserRepository
	jwtSecret string
	issuer    *servicetoken.Issuer
}

func NewServer(repo *db.UserRepository, jwtSecret string, issuer *servicetoken.Issuer) *Server {
	return &Server{repo: repo, jwtSecret: jwtSecret, issuer: issuer}
}

// IssueServiceToken troca client_id/client_secret de um serviço por um token
// curto com os escopos dele (client credentials, item 9.1).
func (s *Server) IssueServiceToken(ctx context.Context, req *authpb.IssueServiceTokenRequest) (*authpb.IssueServiceTokenResponse, error) {
	if s.issuer == nil {
		return nil, status.Error(codes.Unavailable, "emissão de token de serviço não configurada")
	}
	token, ttl, err := s.issuer.Issue(req.ClientId, req.ClientSecret)
	if err != nil {
		if errors.Is(err, servicetoken.ErrInvalidClient) {
			slog.WarnContext(ctx, "credenciais de serviço recusadas", "client_id", req.ClientId)
			return nil, status.Error(codes.Unauthenticated, "credenciais de serviço inválidas")
		}
		return nil, status.Errorf(codes.Internal, "falha ao emitir token de serviço: %v", err)
	}
	return &authpb.IssueServiceTokenResponse{AccessToken: token, ExpiresInSeconds: int64(ttl.Seconds())}, nil
}

func (s *Server) CreateUser(ctx context.Context, req *authpb.CreateUserRequest) (*authpb.CreateUserResponse, error) {
	if req.Role != "admin" && req.Role != "operador" {
		return nil, status.Errorf(codes.InvalidArgument, "papel %q inválido: use 'admin' ou 'operador'", req.Role)
	}
	if req.Email == "" || req.Password == "" {
		return nil, status.Error(codes.InvalidArgument, "e-mail e senha são obrigatórios")
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "erro ao gerar hash da senha: %v", err)
	}

	user := &db.User{
		Email:        req.Email,
		PasswordHash: hash,
		Role:         req.Role,
	}

	if err := s.repo.Create(user); err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return nil, status.Errorf(codes.AlreadyExists, "já existe usuário com o e-mail %q", req.Email)
		}
		return nil, status.Errorf(codes.Internal, "erro ao criar usuário: %v", err)
	}

	return &authpb.CreateUserResponse{UserId: user.ID}, nil
}

func (s *Server) Login(ctx context.Context, req *authpb.LoginRequest) (*authpb.LoginResponse, error) {
	user, err := s.repo.FindByEmail(req.Email)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, status.Error(codes.Unauthenticated, "credenciais inválidas")
		}
		return nil, status.Errorf(codes.Internal, "erro ao buscar usuário: %v", err)
	}

	if err := auth.CheckPassword(req.Password, user.PasswordHash); err != nil {
		return nil, status.Error(codes.Unauthenticated, "credenciais inválidas")
	}

	token, err := auth.GenerateToken(user.ID, user.Role, s.jwtSecret)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "erro ao gerar token: %v", err)
	}

	return &authpb.LoginResponse{Token: token}, nil
}

func (s *Server) ValidateToken(ctx context.Context, req *authpb.ValidateTokenRequest) (*authpb.ValidateTokenResponse, error) {
	claims, err := auth.ValidateToken(req.Token, s.jwtSecret)
	if err != nil {
		return &authpb.ValidateTokenResponse{Valid: false}, nil
	}

	return &authpb.ValidateTokenResponse{
		Valid:  true,
		UserId: claims.Subject,
		Role:   claims.Role,
	}, nil
}
