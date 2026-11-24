// Package relay move os eventos da tabela outbox para o RabbitMQ (ADR-0007 §2).
package relay

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"mtv-erp/purchasing-service/internal/db"
	"mtv-erp/purchasing-service/internal/interceptors"
)

type EventStore interface {
	FetchUnpublished(limit int) ([]db.OutboxEvent, error)
	MarkPublished(id string) error
}

type EventPublisher interface {
	Publish(ctx context.Context, eventID, eventType string, payload []byte) error
}

type Config struct {
	Interval       time.Duration
	BatchSize      int
	PublishTimeout time.Duration
}

const (
	defaultInterval       = 2 * time.Second
	defaultBatchSize      = 100
	defaultPublishTimeout = 5 * time.Second
)

type Relay struct {
	store     EventStore
	publisher EventPublisher
	cfg       Config
	failing   bool
}

// New troca valores não positivos da config pelos padrões: BatchSize 0 faria
// o relay buscar sem parar e Interval 0 faz o time.NewTicker entrar em pânico.
func New(store EventStore, publisher EventPublisher, cfg Config) *Relay {
	if cfg.Interval <= 0 {
		cfg.Interval = defaultInterval
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = defaultBatchSize
	}
	if cfg.PublishTimeout <= 0 {
		cfg.PublishTimeout = defaultPublishTimeout
	}
	return &Relay{store: store, publisher: publisher, cfg: cfg}
}

// Run roda até o ctx ser cancelado. A cada intervalo esvazia a outbox em lotes;
// se um lote veio cheio, busca o próximo na hora em vez de esperar o intervalo.
func (r *Relay) Run(ctx context.Context) {
	slog.Info("relay da outbox iniciado", "interval", r.cfg.Interval.String(), "batch_size", r.cfg.BatchSize)
	ticker := time.NewTicker(r.cfg.Interval)
	defer ticker.Stop()

	for {
		for {
			published, err := r.PublishPending(ctx)
			if published > 0 {
				slog.Info("eventos da outbox publicados", "count", published)
			}
			if err != nil {
				// Loga só a transição para falha, não a cada 2s enquanto o broker estiver fora.
				if !r.failing && ctx.Err() == nil {
					slog.Warn("relay da outbox: publicação falhando, tentando de novo a cada intervalo", "error", err)
				}
				r.failing = true
				break
			}
			if r.failing {
				slog.Info("relay da outbox: publicação normalizada")
				r.failing = false
			}
			if published < r.cfg.BatchSize || ctx.Err() != nil {
				break
			}
		}

		select {
		case <-ctx.Done():
			slog.Info("relay da outbox parado")
			return
		case <-ticker.C:
		}
	}
}

// PublishPending publica um lote de eventos pendentes, em ordem. Para no
// primeiro erro para não publicar fora de ordem; o evento que falhou continua
// pendente e volta na próxima rodada. Retorna quantos foram publicados e marcados.
func (r *Relay) PublishPending(ctx context.Context) (int, error) {
	events, err := r.store.FetchUnpublished(r.cfg.BatchSize)
	if err != nil {
		return 0, fmt.Errorf("falha ao buscar eventos pendentes: %w", err)
	}

	for i, event := range events {
		if ctx.Err() != nil {
			return i, ctx.Err()
		}

		publishCtx, cancel := context.WithTimeout(eventContext(ctx, event), r.cfg.PublishTimeout)
		publishCtx, span := tracer.Start(publishCtx, "publish "+event.EventType, trace.WithSpanKind(trace.SpanKindProducer))
		err := r.publisher.Publish(publishCtx, event.ID, event.EventType, event.Payload)
		if err != nil {
			span.RecordError(err)
		}
		span.End()
		cancel()
		if err != nil {
			return i, fmt.Errorf("falha ao publicar evento %s: %w", event.ID, err)
		}

		// Se isto falhar, o evento já está no broker e será publicado de novo na
		// próxima rodada: duplicata esperada (at-least-once), o consumidor é idempotente.
		if err := r.store.MarkPublished(event.ID); err != nil {
			return i, fmt.Errorf("evento %s publicado mas não marcado: %w", event.ID, err)
		}

		slog.Debug("evento publicado", "event_id", event.ID, "event_type", event.EventType)
	}

	return len(events), nil
}

var tracer = otel.Tracer("mtv-erp/purchasing-service/relay")

// eventContext devolve um context com a correlação da requisição que criou o
// evento (traceparent e request_id gravados na outbox). Assim o span de publish
// fica filho do span da compra, e o publisher repassa os dois nos headers.
func eventContext(ctx context.Context, event db.OutboxEvent) context.Context {
	if event.Traceparent != "" {
		ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier{"traceparent": event.Traceparent})
	}
	if event.RequestID != "" {
		ctx = interceptors.WithRequestID(ctx, event.RequestID)
	}
	return ctx
}
