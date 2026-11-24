package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	httpSwagger "github.com/swaggo/http-swagger/v2"
	_ "mtv-erp/api-gateway/docs"
	"mtv-erp/api-gateway/internal/auth"
	"mtv-erp/api-gateway/internal/clients/viacep"
	"mtv-erp/api-gateway/internal/config"
	"mtv-erp/api-gateway/internal/handlers"
	"mtv-erp/api-gateway/internal/health"
	"mtv-erp/api-gateway/internal/logging"
	"mtv-erp/api-gateway/internal/metrics"
	"mtv-erp/api-gateway/internal/observability"
	authv1 "mtv-erp/api-gateway/internal/pb/auth/v1"
	catalogv1 "mtv-erp/api-gateway/internal/pb/catalog/v1"
	inventoryv1 "mtv-erp/api-gateway/internal/pb/inventory/v1"
	purchasingv1 "mtv-erp/api-gateway/internal/pb/purchasing/v1"
	"mtv-erp/api-gateway/internal/ratelimit"
	"mtv-erp/api-gateway/internal/servicetoken"
)

// @title MTV ERP API
// @version 1.0
// @description API REST do ERP de arroz. Porta de entrada pros serviços de catálogo, compras, estoque e autenticação.
// @BasePath /api/v1
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Use o formato: Bearer <token>
func main() {
	// Criando Logger que escreve em JSON
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	ctx := context.Background()

	//Observability
	shutdownTracer, err := observability.InitTracer(ctx, "api-gateway")
	if err != nil {
		slog.Error("falha ao inciar tracing", "error", err)
		os.Exit(1)
	}
	defer shutdownTracer(ctx)

	// Config
	cfg, err := config.Load()
	if err != nil {
		slog.Error("falha ao carregar configuração", "error", err)
		os.Exit(1) // fail-fast
	}

	// Clients gRPC. Toda chamada de saída leva o traceparent (otelgrpc, item 8.4)
	// e o X-Request-Id da borda (item 8.2) no metadata.
	// Item 9.1: conexão própria com o auth só para pedir o token de serviço do
	// gateway (sem credencial — pedir o token não pode exigir um token).
	tokenConn, err := grpc.NewClient(cfg.AuthServiceAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
	)
	if err != nil {
		slog.Error("falha ao conectar com o auth-service (token de serviço)", "error", err)
		os.Exit(1)
	}
	defer tokenConn.Close()
	serviceToken := servicetoken.NewTokenSource(authv1.NewAuthServiceClient(tokenConn), cfg.ServiceClientID, cfg.ServiceClientSecret)

	dialOptions := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()), // Sem TLS/mTLS no momento
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithUnaryInterceptor(forwardRequestID),
		grpc.WithPerRPCCredentials(serviceToken), // item 9.1: token de serviço em toda chamada
	}

	catalogConn, err := grpc.NewClient(cfg.CatalogServiceAddr, dialOptions...)
	if err != nil {
		slog.Error("falha ao conectar com o catalog-service", "error", err)
		os.Exit(1)
	}
	defer catalogConn.Close()
	catalogClient := catalogv1.NewCatalogServiceClient(catalogConn)

	authConn, err := grpc.NewClient(cfg.AuthServiceAddr, dialOptions...)
	if err != nil {
		slog.Error("falha ao conectar com o auth-service", "error", err)
		os.Exit(1)
	}
	defer authConn.Close()
	authClient := authv1.NewAuthServiceClient(authConn)

	purchasingConn, err := grpc.NewClient(cfg.PurchasingServiceAddr, dialOptions...)
	if err != nil {
		slog.Error("falha ao conectar com o purchasing-service", "error", err)
		os.Exit(1)
	}
	defer purchasingConn.Close()
	purchasingClient := purchasingv1.NewPurchasingServiceClient(purchasingConn)

	inventoryConn, err := grpc.NewClient(cfg.InventoryServiceAddr, dialOptions...)
	if err != nil {
		slog.Error("falha ao conectar com o inventory-service", "error", err)
		os.Exit(1)
	}
	defer inventoryConn.Close()
	inventoryClient := inventoryv1.NewInventoryServiceClient(inventoryConn)

	// Itens 7.1–7.3: 2s por tentativa × até 3 tentativas com backoff cabem no
	// timeout de 10s da requisição; o circuit breaker fica por cima do retry.
	viacepClient := viacep.NewResilientClient(viacep.NewClient(cfg.ViaCEPBaseURL, 2*time.Second), viacep.DefaultResilienceConfig())

	r := chi.NewRouter()
	// Middlewares
	r.Use(middleware.RequestID) // Item 8.2: gera (ou aceita do cliente) o X-Request-Id na borda
	r.Use(echoRequestID)        // devolve o ID no header da resposta, pra quem chamou poder citar
	r.Use(logging.Middleware)   // Item 8.1: log estruturado (slog JSON) com request_id
	r.Use(middleware.Recoverer) // (um panic vira 500 em vez de derrubar o processo)
	r.Use(metrics.Middleware)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins: cfg.CORSAllowedOrigins,
		AllowedMethods: []string{"GET", "POST", "PATCH", "OPTIONS"},
		AllowedHeaders: []string{"Authorization", "Content-Type"},
		MaxAge:         300,
	}))
	r.Use(middleware.Timeout(10 * time.Second))            // Timer
	r.Use(middleware.AllowContentType("application/json")) // Filtra apenas JSON com 415

	r.Get("/healthz", health.LivenessHandler)
	r.Get("/readyz", health.ReadinessHandler)
	r.Handle("/metrics", promhttp.Handler())
	r.Get("/swagger/*", httpSwagger.Handler(httpSwagger.URL("/swagger/doc.json")))

	// Routes
	r.Route("/api/v1", func(r chi.Router) {
		// Item 7.4: login é alvo de força bruta → 5 tentativas por minuto por IP (429).
		r.With(ratelimit.PerIP(5, time.Minute)).Post("/auth/login", handlers.HandleLogin(authClient))

		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAuth(authClient)) // Item 9.2: sem token/token inválido → 401
			// Item 9.4: cadastros (produto, fornecedor, unidade) só admin → 403 para operador.
			// Leitura, estoque e lançamento de compra: qualquer usuário autenticado.
			adminOnly := auth.RequireRole("admin")
			r.With(adminOnly).Post("/users", handlers.HandleCreateUser(authClient))

			r.Route("/products", func(r chi.Router) {
				r.Get("/", handlers.HandleListProducts(catalogClient))
				r.With(adminOnly).Post("/", handlers.HandleCreateProduct(catalogClient))
				r.Route("/{id}", func(r chi.Router) {
					r.Get("/", handlers.HandleGetProduct(catalogClient))
					r.With(adminOnly).Patch("/", handlers.HandleDeactivateProduct(catalogClient))
					r.Get("/stock", handlers.HandleGetProductStock(inventoryClient))
				})
			})
			r.Route("/suppliers", func(r chi.Router) {
				r.Get("/", handlers.HandleListSuppliers(catalogClient))
				r.With(adminOnly).Post("/", handlers.HandleCreateSupplier(catalogClient))
				r.Route("/{id}", func(r chi.Router) {
					r.Get("/", handlers.HandleGetSupplier(catalogClient))
					r.With(adminOnly).Patch("/", handlers.HandleDeactivateSupplier(catalogClient))
				})
			})
			r.Get("/lots/{id}", handlers.HandleGetLotDetails(inventoryClient))

			r.Route("/units", func(r chi.Router) {
				r.Get("/", handlers.HandleListUnits(catalogClient))
				r.With(adminOnly).Post("/", handlers.HandleCreateUnit(catalogClient))
				r.Get("/{id}/conversion", handlers.HandleConvertUnit(catalogClient))
			})
			r.Post("/purchases", handlers.HandleCreatePurchase(purchasingClient))
			r.Get("/addresses/{cep}", handlers.HandleGetAddress(viacepClient))
		})
	})

	slog.Info("service iniciado", "service", "api-gateway", "env", cfg.Environment, "port", cfg.Port)

	// Inicia HTTP
	addr := ":" + cfg.Port
	// Item 8.4: o span da requisição nasce aqui na borda (lê traceparent se o
	// cliente mandou) e os clients gRPC acima o propagam para os serviços.
	handler := otelhttp.NewHandler(r, "api-gateway", otelhttp.WithSpanNameFormatter(func(_ string, req *http.Request) string {
		return req.Method + " " + req.URL.Path
	}))
	if err := http.ListenAndServe(addr, handler); err != nil {
		slog.Error("servidor parou", "error", err)
		os.Exit(1)
	}
}

// echoRequestID devolve o request ID no header X-Request-Id da resposta.
func echoRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(middleware.RequestIDHeader, middleware.GetReqID(r.Context()))
		next.ServeHTTP(w, r)
	})
}

// forwardRequestID copia o request ID gerado na borda (chi middleware.RequestID)
// para o metadata "x-request-id" de cada chamada gRPC de saída.
func forwardRequestID(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	if id := middleware.GetReqID(ctx); id != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "x-request-id", id)
	}
	return invoker(ctx, method, req, reply, cc, opts...)
}
