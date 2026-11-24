package main

import (
	"log/slog"
	"net/http"
	"os"

	"context"
	grpcprom "github.com/grpc-ecosystem/go-grpc-middleware/providers/prometheus"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	grpchealth "google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
	"mtv-erp/catalog-service/internal/config"
	"mtv-erp/catalog-service/internal/db"
	"mtv-erp/catalog-service/internal/grpcserver"
	"mtv-erp/catalog-service/internal/health"
	"mtv-erp/catalog-service/internal/interceptors"
	"mtv-erp/catalog-service/internal/observability"
	catalogv1 "mtv-erp/catalog-service/internal/pb/catalog/v1"
	"mtv-erp/catalog-service/internal/servicetoken"
	"net"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	ctx := context.Background()

	shutdownTracer, err := observability.InitTracer(ctx, "catalog-service")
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
		slog.Error("Falha ao conectar com o banco", "error", err)
		os.Exit(1)
	}

	slog.Info("Conectado ao banco de dados")
	productRepo := db.NewProductRepository(database)
	unitRepo := db.NewUnitOfMeasureRepository(database)
	supplierRepo := db.NewSupplierRepository(database)

	srvMetrics := grpcprom.NewServerMetrics(
		grpcprom.WithServerHandlingTimeHistogram(
			grpcprom.WithHistogramBuckets([]float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1}),
		),
	)

	prometheus.MustRegister(srvMetrics)

	servicePublicKey, err := servicetoken.ParsePublicKey(cfg.ServiceTokenPublicKey)
	if err != nil {
		slog.Error("SERVICE_TOKEN_PUBLIC_KEY inválida", "error", err)
		os.Exit(1)
	}
	serviceTokenVerifier := servicetoken.NewVerifier(servicePublicKey)

	grpcServer := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(
			srvMetrics.UnaryServerInterceptor(),
			interceptors.Recovery(),
			interceptors.Logging(),
			// Item 9.1/9.4: só serviço com token válido e o escopo do método entra.
			servicetoken.UnaryServerInterceptor(serviceTokenVerifier, map[string]string{
				catalogv1.CatalogService_CreateProduct_FullMethodName:       "catalog:write",
				catalogv1.CatalogService_DeactivateProduct_FullMethodName:   "catalog:write",
				catalogv1.CatalogService_CreateSupplier_FullMethodName:      "catalog:write",
				catalogv1.CatalogService_DeactivateSupplier_FullMethodName:  "catalog:write",
				catalogv1.CatalogService_CreateUnitOfMeasure_FullMethodName: "catalog:write",
				catalogv1.CatalogService_ListProducts_FullMethodName:        "catalog:read",
				catalogv1.CatalogService_GetProduct_FullMethodName:          "catalog:read",
				catalogv1.CatalogService_ListSuppliers_FullMethodName:       "catalog:read",
				catalogv1.CatalogService_GetSupplier_FullMethodName:         "catalog:read",
				catalogv1.CatalogService_ListUnitsOfMeasure_FullMethodName:  "catalog:read",
				catalogv1.CatalogService_ConvertToKg_FullMethodName:         "catalog:read",
				catalogv1.CatalogService_ConvertFromKg_FullMethodName:       "catalog:read",
			}),
		),
	)

	catalogv1.RegisterCatalogServiceServer(grpcServer, grpcserver.NewServer(productRepo, unitRepo, supplierRepo))

	srvMetrics.InitializeMetrics(grpcServer)

	reflection.Register(grpcServer)
	healthServer := grpchealth.NewServer()
	grpc_health_v1.RegisterHealthServer(grpcServer, healthServer)
	healthServer.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)

	lis, err := net.Listen("tcp", ":"+cfg.GRPCPort)
	if err != nil {
		slog.Error("falha ao abrir porta gRPC", "error", err)
		os.Exit(1)
	}

	go func() {
		slog.Info("servidor gRPC iniciado", "port", cfg.GRPCPort)
		if err := grpcServer.Serve(lis); err != nil {
			slog.Error("servidor gRPC parou", "error", err)
			os.Exit(1)
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", health.LivenessHandler)
	mux.HandleFunc("/readyz", health.ReadinessHandler)
	mux.Handle("/metrics", promhttp.Handler())

	slog.Info("serviço iniciado", "service", "catalog-service", "env", cfg.Environment, "port", cfg.Port)

	addr := ":" + cfg.Port
	if err := http.ListenAndServe(addr, mux); err != nil {
		slog.Error("servidor parou", "error", err)
		os.Exit(1)
	}

}
