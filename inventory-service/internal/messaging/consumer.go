// Package messaging consome eventos do RabbitMQ (ADR-0007 §4 e §5).
package messaging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"mtv-erp/inventory-service/internal/interceptors"
)

const dialTimeout = 5 * time.Second

var messagesTotal = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "inventory_messages_processed_total",
	Help: "Mensagens consumidas do RabbitMQ, por fila e resultado (ack, dead_letter, requeue).",
}, []string{"queue", "result"})

// PermanentError marca um erro que não vai sumir tentando de novo (payload
// inválido): a mensagem vai para a dead-letter queue em vez de voltar pra fila.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

func Permanent(err error) error { return &PermanentError{Err: err} }

func IsPermanent(err error) bool {
	var p *PermanentError
	return errors.As(err, &p)
}

// Handler processa o corpo de uma mensagem. nil = ack; erro permanente =
// dead-letter; qualquer outro erro = volta pra fila depois de RetryDelay.
type Handler func(ctx context.Context, body []byte) error

type ConsumerConfig struct {
	URL                string
	Exchange           string // exchange topic do publicador
	RoutingKey         string
	Queue              string
	DeadLetterExchange string
	DeadLetterQueue    string
	Prefetch           int
	RetryDelay         time.Duration
	// DeliveryLimit: depois de tantas entregas sem sucesso a mensagem vai pra
	// DLQ (x-delivery-limit da quorum queue), para erro "transitório" eterno não
	// virar laço infinito. Com RetryDelay de 2s, 150 entregas ≈ 5 min.
	DeliveryLimit int
}

type Consumer struct {
	cfg     ConsumerConfig
	handler Handler
	failing bool
}

func NewConsumer(cfg ConsumerConfig, handler Handler) *Consumer {
	if cfg.Prefetch <= 0 {
		cfg.Prefetch = 10
	}
	if cfg.RetryDelay <= 0 {
		cfg.RetryDelay = 2 * time.Second
	}
	if cfg.DeliveryLimit <= 0 {
		cfg.DeliveryLimit = 150
	}
	return &Consumer{cfg: cfg, handler: handler}
}

// Run consome até o ctx ser cancelado, reconectando se o broker cair.
func (c *Consumer) Run(ctx context.Context) {
	slog.Info("consumidor iniciado", "queue", c.cfg.Queue)
	for {
		err := c.consume(ctx)
		if ctx.Err() != nil {
			slog.Info("consumidor parado", "queue", c.cfg.Queue)
			return
		}
		var amqpErr *amqp.Error
		if errors.As(err, &amqpErr) && amqpErr.Code == amqp.PreconditionFailed {
			// Erro de configuração (fila existente com outros argumentos): não se
			// resolve sozinho, então loga em toda tentativa em vez de só na primeira.
			slog.Error("topologia do RabbitMQ incompatível; consumidor NÃO está consumindo — apague/recrie a fila ou ajuste a config", "queue", c.cfg.Queue, "error", err)
			c.failing = true
		} else if !c.failing {
			slog.Warn("consumidor desconectado, tentando reconectar a cada intervalo", "queue", c.cfg.Queue, "error", err)
			c.failing = true
		}
		if !sleep(ctx, c.cfg.RetryDelay) {
			slog.Info("consumidor parado", "queue", c.cfg.Queue)
			return
		}
	}
}

func (c *Consumer) consume(ctx context.Context) error {
	conn, err := amqp.DialConfig(c.cfg.URL, amqp.Config{Dial: amqp.DefaultDial(dialTimeout)})
	if err != nil {
		return fmt.Errorf("falha ao conectar no RabbitMQ: %w", err)
	}
	defer conn.CloseDeadline(time.Now().Add(2 * time.Second))

	ch, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("falha ao abrir canal: %w", err)
	}

	if err := c.declareTopology(ch); err != nil {
		return err
	}
	if err := ch.Qos(c.cfg.Prefetch, 0, false); err != nil {
		return fmt.Errorf("falha ao configurar prefetch: %w", err)
	}

	deliveries, err := ch.Consume(c.cfg.Queue, "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("falha ao consumir a fila %s: %w", c.cfg.Queue, err)
	}

	if c.failing {
		slog.Info("consumidor reconectado", "queue", c.cfg.Queue)
		c.failing = false
	} else {
		slog.Info("consumidor conectado", "queue", c.cfg.Queue)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case d, ok := <-deliveries:
			if !ok {
				return errors.New("canal de entregas fechado pelo broker")
			}
			c.handle(ctx, d)
		}
	}
}

// declareTopology é idempotente: exchange do publicador, DLX + DLQ e a fila
// com dead-letter configurado, ligada à exchange pela routing key.
func (c *Consumer) declareTopology(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(c.cfg.Exchange, "topic", true, false, false, false, nil); err != nil {
		return fmt.Errorf("falha ao declarar exchange %s: %w", c.cfg.Exchange, err)
	}
	if err := ch.ExchangeDeclare(c.cfg.DeadLetterExchange, "direct", true, false, false, false, nil); err != nil {
		return fmt.Errorf("falha ao declarar exchange %s: %w", c.cfg.DeadLetterExchange, err)
	}
	if _, err := ch.QueueDeclare(c.cfg.DeadLetterQueue, true, false, false, false, nil); err != nil {
		return fmt.Errorf("falha ao declarar fila %s: %w", c.cfg.DeadLetterQueue, err)
	}
	if err := ch.QueueBind(c.cfg.DeadLetterQueue, c.cfg.DeadLetterQueue, c.cfg.DeadLetterExchange, false, nil); err != nil {
		return fmt.Errorf("falha ao ligar fila %s: %w", c.cfg.DeadLetterQueue, err)
	}
	if _, err := ch.QueueDeclare(c.cfg.Queue, true, false, false, false, amqp.Table{
		"x-queue-type":              "quorum",
		"x-delivery-limit":          c.cfg.DeliveryLimit,
		"x-dead-letter-exchange":    c.cfg.DeadLetterExchange,
		"x-dead-letter-routing-key": c.cfg.DeadLetterQueue,
	}); err != nil {
		return fmt.Errorf("falha ao declarar fila %s: %w", c.cfg.Queue, err)
	}
	if err := ch.QueueBind(c.cfg.Queue, c.cfg.RoutingKey, c.cfg.Exchange, false, nil); err != nil {
		return fmt.Errorf("falha ao ligar fila %s: %w", c.cfg.Queue, err)
	}
	return nil
}

func (c *Consumer) handle(ctx context.Context, d amqp.Delivery) {
	// Itens 8.2/8.4: continua o trace e o request_id de quem publicou (headers AMQP).
	ctx = otel.GetTextMapPropagator().Extract(ctx, headerCarrier(d.Headers))
	requestID, _ := d.Headers[interceptors.RequestIDKey].(string)
	ctx = interceptors.WithRequestID(ctx, requestID)
	ctx, span := tracer.Start(ctx, "consume "+c.cfg.Queue, trace.WithSpanKind(trace.SpanKindConsumer))
	defer span.End()

	log := slog.With("queue", c.cfg.Queue, "message_id", d.MessageId, "redelivered", d.Redelivered,
		"request_id", requestID, "trace_id", span.SpanContext().TraceID().String())

	err := c.safeHandle(ctx, d.Body)
	if err != nil {
		span.RecordError(err)
	}
	switch {
	case err == nil:
		if ackErr := d.Ack(false); ackErr != nil {
			log.Warn("falha no ack; a mensagem será reentregue (o handler é idempotente)", "error", ackErr)
			return
		}
		messagesTotal.WithLabelValues(c.cfg.Queue, "ack").Inc()

	case IsPermanent(err):
		log.Error("mensagem inválida enviada para a dead-letter queue", "dead_letter_queue", c.cfg.DeadLetterQueue, "error", err)
		_ = d.Nack(false, false)
		messagesTotal.WithLabelValues(c.cfg.Queue, "dead_letter").Inc()

	default:
		// Erro transitório (ex.: banco fora): espera antes de devolver, senão a
		// mesma mensagem volta na hora e vira um laço quente.
		log.Warn("falha ao processar mensagem, volta para a fila", "retry_in", c.cfg.RetryDelay.String(), "error", err)
		sleep(ctx, c.cfg.RetryDelay)
		_ = d.Nack(false, true)
		messagesTotal.WithLabelValues(c.cfg.Queue, "requeue").Inc()
	}
}

// safeHandle converte pânico do handler em erro permanente: a mensagem vai pra
// DLQ (para análise) em vez de derrubar o processo e voltar a derrubá-lo a
// cada reinício (CrashLoop).
func (c *Consumer) safeHandle(ctx context.Context, body []byte) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = Permanent(fmt.Errorf("pânico no handler: %v", r))
		}
	}()
	return c.handler(ctx, body)
}

// sleep espera d ou até o ctx ser cancelado; retorna false se foi cancelado.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

var tracer = otel.Tracer("mtv-erp/inventory-service/messaging")

// headerCarrier adapta os headers AMQP ao TextMapCarrier do OpenTelemetry.
type headerCarrier amqp.Table

func (h headerCarrier) Get(key string) string {
	v, _ := h[key].(string)
	return v
}

func (h headerCarrier) Set(key, value string) { h[key] = value }

func (h headerCarrier) Keys() []string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	return keys
}
