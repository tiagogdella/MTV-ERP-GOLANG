package interceptors

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// RequestIDKey é o metadata gRPC (e header AMQP) que carrega o correlation ID
// gerado na borda (api-gateway). Item 8.2.
const RequestIDKey = "x-request-id"

type requestIDCtxKey struct{}

// WithRequestID guarda o request ID no context.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDCtxKey{}, id)
}

// RequestIDFromContext devolve o request ID da requisição em andamento ("" se não houver).
func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDCtxKey{}).(string)
	return id
}

// requestIDFromIncoming lê o request ID do metadata recebido; se quem chamou não
// mandou (ex.: grpcurl direto no serviço), gera um para não perder a correlação.
func requestIDFromIncoming(ctx context.Context) string {
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if values := md.Get(RequestIDKey); len(values) > 0 && values[0] != "" {
			return values[0]
		}
	}
	return uuid.NewString()
}

// ForwardRequestID é o interceptor de CLIENTE: repassa o request ID da
// requisição atual para a próxima chamada gRPC (serviço → serviço).
func ForwardRequestID() grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if id := RequestIDFromContext(ctx); id != "" {
			ctx = metadata.AppendToOutgoingContext(ctx, RequestIDKey, id)
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}
