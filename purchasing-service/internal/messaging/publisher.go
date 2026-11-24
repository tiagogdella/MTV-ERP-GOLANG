package messaging

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"

	"mtv-erp/purchasing-service/internal/interceptors"
)

const ContentTypeProtobuf = "application/x-protobuf"

const (
	PurchasingExchange = "purchasing.events"
	dialTimeout        = 5 * time.Second
	closeTimeout       = 2 * time.Second
)

var (
	ErrUnroutable      = errors.New("evento não roteado para nenhuma fila")
	ErrPublisherClosed = errors.New("publisher fechado")
)

// Publisher publica eventos numa exchange topic com publisher confirms.
// Reabre conexão/canal sozinho na próxima publicação se o broker cair.
type Publisher struct {
	url      string
	exchange string

	mu      sync.Mutex
	conn    *amqp.Connection
	ch      *amqp.Channel
	returns chan amqp.Return
	closed  bool
}

func NewPublisher(url, exchange string) (*Publisher, error) {
	p := &Publisher{url: url, exchange: exchange}
	if err := p.connect(context.Background()); err != nil {
		return nil, err
	}
	return p, nil
}

// NewDeferredPublisher não conecta agora: a conexão é aberta na primeira
// publicação. Usado quando o broker está fora na subida — lançar compra não
// depende do RabbitMQ estar no ar (ADR-0007).
func NewDeferredPublisher(url, exchange string) *Publisher {
	return &Publisher{url: url, exchange: exchange}
}

// connect usa o menor prazo entre dialTimeout e o deadline do ctx, para não
// segurar o mutex além do que quem chamou Publish está disposto a esperar.
func (p *Publisher) connect(ctx context.Context) error {
	timeout := dialTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < timeout {
			timeout = remaining
		}
	}
	if timeout <= 0 {
		return fmt.Errorf("falha ao conectar no RabbitMQ: %w", context.DeadlineExceeded)
	}

	conn, err := amqp.DialConfig(p.url, amqp.Config{Dial: amqp.DefaultDial(timeout)})
	if err != nil {
		return fmt.Errorf("falha ao conectar no RabbitMQ: %w", err)
	}

	ch, err := conn.Channel()
	if err != nil {
		conn.Close()
		return fmt.Errorf("falha ao abrir canal no RabbitMQ: %w", err)
	}

	if err := ch.ExchangeDeclare(p.exchange, "topic", true, false, false, false, nil); err != nil {
		conn.Close()
		return fmt.Errorf("falha ao declarar exchange %s: %w", p.exchange, err)
	}

	if err := ch.Confirm(false); err != nil {
		conn.Close()
		return fmt.Errorf("falha ao ativar publisher confirms: %w", err)
	}

	p.conn = conn
	p.ch = ch
	p.returns = ch.NotifyReturn(make(chan amqp.Return, 1))
	return nil
}

// Publish só retorna nil depois que o broker confirmou a mensagem e ela foi
// roteada para pelo menos uma fila. Qualquer erro = não marcar como publicado.
func (p *Publisher) Publish(ctx context.Context, eventID, eventType string, payload []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return ErrPublisherClosed
	}

	if p.ch == nil || p.ch.IsClosed() {
		p.closeLocked()
		if err := p.connect(ctx); err != nil {
			return err
		}
	}

	confirm, err := p.ch.PublishWithDeferredConfirmWithContext(ctx, p.exchange, eventType, true, false, amqp.Publishing{
		Headers:      correlationHeaders(ctx),
		ContentType:  ContentTypeProtobuf,
		DeliveryMode: amqp.Persistent,
		MessageId:    eventID,
		Type:         eventType,
		Timestamp:    time.Now(),
		Body:         payload,
	})
	if err != nil {
		return fmt.Errorf("falha ao publicar evento %s: %w", eventID, err)
	}

	acked, err := confirm.WaitContext(ctx)
	if err != nil {
		// Confirm e possível return deste evento ainda podem chegar depois; descarta o
		// canal para que não contaminem a próxima publicação.
		p.closeLocked()
		return fmt.Errorf("sem confirmação do broker para o evento %s: %w", eventID, err)
	}
	if !acked {
		return fmt.Errorf("evento %s não confirmado pelo broker (nack ou canal fechado)", eventID)
	}

	return p.checkReturned(eventID)
}

// Com mandatory=true, mensagem sem fila volta como basic.return ANTES do ack
// (mesmo goroutine leitor da biblioteca), então a esta altura o return deste
// evento, se existir, já está no buffer. Returns de outros eventos são descartados.
func (p *Publisher) checkReturned(eventID string) error {
	for {
		select {
		case ret, ok := <-p.returns:
			if !ok {
				return nil
			}
			if ret.MessageId == eventID {
				return fmt.Errorf("%w: evento %s, routing key %s", ErrUnroutable, ret.MessageId, ret.RoutingKey)
			}
		default:
			return nil
		}
	}
}

func (p *Publisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	return p.closeLocked()
}

func (p *Publisher) closeLocked() error {
	var err error
	if p.conn != nil && !p.conn.IsClosed() {
		// Close() espera o close-ok do broker sem prazo; com broker pendurado
		// isso travaria o desligamento do serviço.
		err = p.conn.CloseDeadline(time.Now().Add(closeTimeout))
	}
	p.conn = nil
	p.ch = nil
	p.returns = nil
	return err
}

// correlationHeaders leva o traceparent (item 8.4) e o x-request-id (item 8.2)
// do context para os headers AMQP — o consumidor continua o mesmo trace.
func correlationHeaders(ctx context.Context) amqp.Table {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	headers := amqp.Table{}
	for k, v := range carrier {
		headers[k] = v
	}
	if id := interceptors.RequestIDFromContext(ctx); id != "" {
		headers[interceptors.RequestIDKey] = id
	}
	return headers
}
