package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	grpcprom "github.com/grpc-ecosystem/go-grpc-middleware/providers/prometheus"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	grpchealth "google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	"mtv-erp/inventory-service/internal/config"
	"mtv-erp/inventory-service/internal/db"
	"mtv-erp/inventory-service/internal/events"
	"mtv-erp/inventory-service/internal/grpcserver"
	"mtv-erp/inventory-service/internal/health"
	"mtv-erp/inventory-service/internal/interceptors"
	"mtv-erp/inventory-service/internal/messaging"
	"mtv-erp/inventory-service/internal/observability"
	inventoryv1 "mtv-erp/inventory-service/internal/pb/inventory/v1"
	"mtv-erp/inventory-service/internal/servicetoken"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// SIGTERM é o que o Kubernetes manda ao parar o pod: cancela este ctx e
	// dispara o desligamento ordenado lá embaixo.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTracer, err := observability.InitTracer(ctx, "inventory-service")
	if err != nil {
		slog.Error("falha ao iniciar tracing", "error", err)
		os.Exit(1)
	}
	defer func() {
		// Sem prazo, o exportador OTLP segura o processo ~10s se o coletor não responde.
		tracerCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		shutdownTracer(tracerCtx)
		slog.Info("serviço desligado")
	}()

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

	lotRepo := db.NewLotsRepository(database)
	movementRepo := db.NewStockMovementRepository(database)

	// Consumidor do evento PurchaseCreated (ADR-0007). RabbitMQ fora não impede
	// o serviço de subir: o consumidor fica tentando reconectar.
	purchaseCreated := events.NewPurchaseCreatedHandler(lotRepo)
	consumer := messaging.NewConsumer(messaging.ConsumerConfig{
		URL:                cfg.RabbitMQURL,
		Exchange:           "purchasing.events",
		RoutingKey:         events.PurchaseCreatedRoutingKey,
		Queue:              "inventory.purchase-created",
		DeadLetterExchange: "inventory.dlx",
		DeadLetterQueue:    "inventory.purchase-created.dlq",
		Prefetch:           10,
		RetryDelay:         2 * time.Second,
		DeliveryLimit:      150,
	}, purchaseCreated.Handle)
	consumerDone := make(chan struct{})
	go func() {
		consumer.Run(ctx)
		close(consumerDone)
	}()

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
				inventoryv1.InventoryService_CreateLot_FullMethodName:         "inventory:write",
				inventoryv1.InventoryService_RegisterMovement_FullMethodName:  "inventory:write",
				inventoryv1.InventoryService_GetStockByProduct_FullMethodName: "inventory:read",
				inventoryv1.InventoryService_GetLotDetails_FullMethodName:     "inventory:read",
			}),
		),
	)

	inventoryv1.RegisterInventoryServiceServer(grpcServer, grpcserver.NewServer(lotRepo, movementRepo))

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

	httpServer := &http.Server{Addr: ":" + cfg.Port, Handler: mux}

	go func() {
		slog.Info("serviço iniciado", "service", "inventory-service", "env", cfg.Environment, "port", cfg.Port)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("servidor parou", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("sinal de parada recebido, desligando")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	healthServer.SetServingStatus("", grpc_health_v1.HealthCheckResponse_NOT_SERVING)
	grpcServer.GracefulStop()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		slog.Error("falha ao desligar servidor HTTP", "error", err)
	}

	select {
	case <-consumerDone:
	case <-shutdownCtx.Done():
		slog.Warn("consumidor não parou a tempo")
	}
}
