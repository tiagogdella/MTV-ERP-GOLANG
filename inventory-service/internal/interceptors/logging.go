package interceptors

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Logging devolve um interceptor que loga toda chamada gRPC: método, duração,
// código de status e os IDs de correlação — request_id (gerado na borda, item
// 8.2) e trace_id (OpenTelemetry, item 8.4). Também põe o request_id no context
// para o handler e para as chamadas que ele fizer adiante (ForwardRequestID).
func Logging() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, serverInfo *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		start := time.Now()
		requestID := requestIDFromIncoming(ctx)
		ctx = WithRequestID(ctx, requestID)
		ctx, info := withCallInfo(ctx)

		resp, err = handler(ctx, req)

		code := status.Code(err)
		level := slog.LevelInfo
		switch code {
		case codes.Internal, codes.Unknown, codes.DataLoss, codes.Unavailable, codes.DeadlineExceeded:
			level = slog.LevelError
		}
		slog.Log(ctx, level, "chamada gRPC",
			"request_id", requestID,
			"trace_id", trace.SpanContextFromContext(ctx).TraceID().String(),
			"caller", info.caller,
			"method", serverInfo.FullMethod,
			"duration_ms", time.Since(start).Milliseconds(),
			"code", code.String(),
		)

		return resp, err
	}
}
