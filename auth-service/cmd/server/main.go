package main

import (
	"log/slog"
	"net"
	"net/http"
	"os"

	"context"
	grpcprom "github.com/grpc-ecosystem/go-grpc-middleware/providers/prometheus"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	authpb "mtv-erp/auth-service/internal/authpb/auth/v1"
	"mtv-erp/auth-service/internal/config"
	"mtv-erp/auth-service/internal/db"
	"mtv-erp/auth-service/internal/grpcserver"
	"mtv-erp/auth-service/internal/health"
	"mtv-erp/auth-service/internal/interceptors"
	"mtv-erp/auth-service/internal/observability"
	"mtv-erp/auth-service/internal/servicetoken"
	"time"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	ctx := context.Background()

	shutdownTracer, err := observability.InitTracer(ctx, "auth-service")
	if err != nil {
		slog.Error("falha ao iniciar tracing", "error", err)
		os.Exit(1)
	}
	defer shutdownTracer(ctx)

	cfg, err := config.Load()
	if err != nil {
		slog.Error("falha ao carregar configuração", "error", err)
		os.Exit(1)
	}

	database, err := db.Connect(cfg.DatabaseURL)
	if err != nil {
		slog.Error("falha ao conectar no banco", "error", err)
		os.Exit(1)
	}

	slog.Info("conectado ao banco de dados")

	repo := db.NewUserRepository(database)

	srvMetrics := grpcprom.NewServerMetrics(
		grpcprom.WithServerHandlingTimeHistogram(
			grpcprom.WithHistogramBuckets([]float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1}),
		),
	)

	prometheus.MustRegister(srvMetrics)

	// Item 9.1: o auth é o emissor dos tokens de serviço e também os exige.
	privateKey, err := servicetoken.ParsePrivateKey(cfg.ServiceTokenPrivateKey)
	if err != nil {
		slog.Error("SERVICE_TOKEN_PRIVATE_KEY inválida", "error", err)
		os.Exit(1)
	}
	clientSecrets, err := servicetoken.ParseClients(cfg.ServiceClients)
	if err != nil {
		slog.Error("SERVICE_CLIENTS inválido", "error", err)
		os.Exit(1)
	}
	issuer := servicetoken.NewIssuer(privateKey, clientSecrets, 5*time.Minute)

	grpcServer := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(
			srvMetrics.UnaryServerInterceptor(),
			interceptors.Recovery(),
			interceptors.Logging(),
			servicetoken.UnaryServerInterceptor(servicetoken.NewVerifier(issuer.PublicKey()), map[string]string{
				authpb.AuthService_Login_FullMethodName:             "auth:login",
				authpb.AuthService_ValidateToken_FullMethodName:     "auth:login",
				authpb.AuthService_CreateUser_FullMethodName:        "auth:users:write",
				authpb.AuthService_IssueServiceToken_FullMethodName: servicetoken.Public,
			}),
		),
	)
	authpb.RegisterAuthServiceServer(grpcServer, grpcserver.NewServer(repo, cfg.JWTSecret, issuer))

	srvMetrics.InitializeMetrics(grpcServer)

	lis, err := net.Listen("tcp", ":"+cfg.GRPCPort)
	if err != nil {
		slog.Error("failed opening GRPC PORT", "error", err)
		os.Exit(1)
	}

	go func() {
		slog.Info("server GRPC initialized", "port", cfg.GRPCPort)
		if err := grpcServer.Serve(lis); err != nil {
			slog.Error("server GRPC stopped", "error", err)
			os.Exit(1)
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", health.LivenessHandler)
	mux.HandleFunc("/readyz", health.ReadinessHandler)
	mux.Handle("/metrics", promhttp.Handler())

	slog.Info("serviço iniciado", "service", "auth-service", "env", cfg.Environment, "port", cfg.Port)

	addr := ":" + cfg.Port
	if err := http.ListenAndServe(addr, mux); err != nil {
		slog.Error("servidor parou", "error", err)
		os.Exit(1)
	}
}
