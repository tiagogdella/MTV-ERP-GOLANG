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
	"google.golang.org/grpc/credentials/insecure"
	grpchealth "google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	"mtv-erp/purchasing-service/internal/config"
	"mtv-erp/purchasing-service/internal/db"
	"mtv-erp/purchasing-service/internal/grpcserver"
	"mtv-erp/purchasing-service/internal/health"
	"mtv-erp/purchasing-service/internal/interceptors"
	"mtv-erp/purchasing-service/internal/messaging"
	"mtv-erp/purchasing-service/internal/observability"
	catalogv1 "mtv-erp/purchasing-service/internal/pb/catalog/v1"
	inventoryv1 "mtv-erp/purchasing-service/internal/pb/inventory/v1"
	purchasingv1 "mtv-erp/purchasing-service/internal/pb/purchasing/v1"
	"mtv-erp/purchasing-service/internal/relay"
	"mtv-erp/purchasing-service/internal/service"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// SIGTERM é o que o Kubernetes manda ao parar o pod: cancela este ctx e
	// dispara o desligamento ordenado lá embaixo.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTracer, err := observability.InitTracer(ctx, "purchasing-service")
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

	//Abrindo conexão com Catalog
	catalogConn, err := grpc.NewClient(cfg.CatalogServiceAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		slog.Error("falha ao conectar com o catalog-service", "error", err)
		os.Exit(1)
	}
	defer catalogConn.Close()
	catalogClient := catalogv1.NewCatalogServiceClient(catalogConn)

	//Abrindo conexão com inventory
	inventoryConn, err := grpc.NewClient(cfg.InventoryServiceAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		slog.Error("falha ao conectar com o inventory-service", "error", err)
		os.Exit(1)
	}
	defer inventoryConn.Close()
	inventoryClient := inventoryv1.NewInventoryServiceClient(inventoryConn)

	purchaseRepo := db.NewPurchaseRepository(database)
	purchaseService := service.NewPurchaseService(purchaseRepo, catalogClient, inventoryClient)

	// RabbitMQ fora na subida não impede o serviço de subir: compras continuam
	// sendo gravadas na outbox e o relay publica quando o broker voltar.
	publisher, err := messaging.NewPublisher(cfg.RabbitMQURL, messaging.PurchasingExchange)
	if err != nil {
		slog.Warn("RabbitMQ indisponível na subida, relay vai tentar conectar a cada rodada", "error", err)
		publisher = messaging.NewDeferredPublisher(cfg.RabbitMQURL, messaging.PurchasingExchange)
	} else {
		slog.Info("Conectado ao RabbitMQ", "exchange", messaging.PurchasingExchange)
	}
	defer publisher.Close()

	outboxRelay := relay.New(db.NewOutboxRepository(database), publisher, relay.Config{
		Interval:       2 * time.Second,
		BatchSize:      100,
		PublishTimeout: 5 * time.Second,
	})
	relayDone := make(chan struct{})
	go func() {
		outboxRelay.Run(ctx)
		close(relayDone)
	}()

	srvMetrics := grpcprom.NewServerMetrics(
		grpcprom.WithServerHandlingTimeHistogram(
			grpcprom.WithHistogramBuckets([]float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1}),
		),
	)

	prometheus.MustRegister(srvMetrics)

	grpcServer := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(
			srvMetrics.UnaryServerInterceptor(),
			interceptors.Recovery(),
			interceptors.Logging(),
		),
	)

	purchasingv1.RegisterPurchasingServiceServer(grpcServer, grpcserver.NewServer(purchaseService))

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
		slog.Info("serviço iniciado", "service", "purchasing-service", "env", cfg.Environment, "port", cfg.Port)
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
	case <-relayDone:
	case <-shutdownCtx.Done():
		slog.Warn("relay não parou a tempo")
	}
}
