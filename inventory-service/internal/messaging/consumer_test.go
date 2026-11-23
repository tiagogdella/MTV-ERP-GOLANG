package messaging

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/rabbitmq"
)

func setupBroker(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	container, err := rabbitmq.Run(ctx, "rabbitmq:3.13-management")
	require.NoError(t, err, "failed to start a docker RabbitMQ container")
	t.Cleanup(func() { container.Terminate(ctx) })
	url, err := container.AmqpURL(ctx)
	require.NoError(t, err)
	return url
}

func testConfig(url string) ConsumerConfig {
	return ConsumerConfig{
		URL:                url,
		Exchange:           "purchasing.events",
		RoutingKey:         "purchase.created",
		Queue:              "inventory.purchase-created",
		DeadLetterExchange: "inventory.dlx",
		DeadLetterQueue:    "inventory.purchase-created.dlq",
		Prefetch:           5,
		RetryDelay:         100 * time.Millisecond,
	}
}

func startConsumer(t *testing.T, cfg ConsumerConfig, handler Handler) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { NewConsumer(cfg, handler).Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("consumidor não parou depois do cancelamento")
		}
	})
}

func openChannel(t *testing.T, url string) *amqp.Channel {
	t.Helper()
	conn, err := amqp.Dial(url)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	ch, err := conn.Channel()
	require.NoError(t, err)
	return ch
}

func publish(t *testing.T, ch *amqp.Channel, body string) {
	t.Helper()
	require.NoError(t, ch.PublishWithContext(context.Background(), "purchasing.events", "purchase.created", false, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent,
		MessageId:    body,
		Body:         []byte(body),
	}))
}

func queueDepth(t *testing.T, ch *amqp.Channel, queue string) int {
	t.Helper()
	q, err := ch.QueueDeclarePassive(queue, true, false, false, false, nil)
	if err != nil {
		return -1
	}
	return q.Messages
}

func waitTopology(t *testing.T, url string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return queueDepth(t, openChannel(t, url), "inventory.purchase-created") >= 0
	}, 10*time.Second, 50*time.Millisecond, "consumidor não declarou a fila")
}

func TestConsumer_AcksProcessedMessages(t *testing.T) {
	url := setupBroker(t)
	var mu sync.Mutex
	var received []string
	startConsumer(t, testConfig(url), func(ctx context.Context, body []byte) error {
		mu.Lock()
		defer mu.Unlock()
		received = append(received, string(body))
		return nil
	})
	waitTopology(t, url)

	ch := openChannel(t, url)
	publish(t, ch, "evento-1")
	publish(t, ch, "evento-2")

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(received) == 2
	}, 5*time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool {
		return queueDepth(t, ch, "inventory.purchase-created") == 0
	}, 5*time.Second, 20*time.Millisecond, "mensagens processadas saem da fila (ack)")
	assert.Equal(t, 0, queueDepth(t, ch, "inventory.purchase-created.dlq"))
}

func TestConsumer_PermanentErrorGoesToDeadLetterQueue(t *testing.T) {
	url := setupBroker(t)
	var calls atomic.Int32
	startConsumer(t, testConfig(url), func(ctx context.Context, body []byte) error {
		calls.Add(1)
		return Permanent(errors.New("payload inválido"))
	})
	waitTopology(t, url)

	ch := openChannel(t, url)
	publish(t, ch, "evento-ruim")

	require.Eventually(t, func() bool {
		return queueDepth(t, ch, "inventory.purchase-created.dlq") == 1
	}, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, 0, queueDepth(t, ch, "inventory.purchase-created"))
	assert.Equal(t, int32(1), calls.Load(), "mensagem inválida não fica voltando em laço")

	msg, ok, err := ch.Get("inventory.purchase-created.dlq", true)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "evento-ruim", string(msg.Body))
}

func TestConsumer_TransientErrorIsRedelivered(t *testing.T) {
	url := setupBroker(t)
	var calls atomic.Int32
	startConsumer(t, testConfig(url), func(ctx context.Context, body []byte) error {
		if calls.Add(1) < 3 {
			return errors.New("banco fora do ar")
		}
		return nil
	})
	waitTopology(t, url)

	ch := openChannel(t, url)
	publish(t, ch, "evento-1")

	require.Eventually(t, func() bool { return calls.Load() >= 3 }, 5*time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool {
		return queueDepth(t, ch, "inventory.purchase-created") == 0
	}, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, 0, queueDepth(t, ch, "inventory.purchase-created.dlq"), "erro transitório não vai pra DLQ")
}

func TestConsumer_MessagesWaitInDurableQueueWhileConsumerIsDown(t *testing.T) {
	url := setupBroker(t)

	// Primeira subida só para declarar a topologia; depois o consumidor "cai".
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		NewConsumer(testConfig(url), func(context.Context, []byte) error { return nil }).Run(ctx)
		close(done)
	}()
	waitTopology(t, url)
	cancel()
	<-done

	ch := openChannel(t, url)
	publish(t, ch, "evento-enquanto-fora")
	require.Eventually(t, func() bool {
		return queueDepth(t, ch, "inventory.purchase-created") == 1
	}, 5*time.Second, 20*time.Millisecond, "mensagem fica guardada na fila durável")

	var got atomic.Value
	startConsumer(t, testConfig(url), func(ctx context.Context, body []byte) error {
		got.Store(string(body))
		return nil
	})
	require.Eventually(t, func() bool { return got.Load() == "evento-enquanto-fora" }, 5*time.Second, 20*time.Millisecond)
}

func TestConsumer_BrokerUnavailableKeepsRetryingUntilCanceled(t *testing.T) {
	cfg := testConfig("amqp://guest:guest@127.0.0.1:1/")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { NewConsumer(cfg, func(context.Context, []byte) error { return nil }).Run(ctx); close(done) }()

	time.Sleep(300 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("Run não deveria parar sozinho com o broker fora")
	default:
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run não parou depois do cancelamento")
	}
}

func TestConsumer_EndlessTransientErrorEndsInDeadLetterQueue(t *testing.T) {
	url := setupBroker(t)
	cfg := testConfig(url)
	cfg.RetryDelay = 10 * time.Millisecond
	cfg.DeliveryLimit = 3
	var calls atomic.Int32
	startConsumer(t, cfg, func(ctx context.Context, body []byte) error {
		calls.Add(1)
		return errors.New("erro que nunca se resolve")
	})
	waitTopology(t, url)

	ch := openChannel(t, url)
	publish(t, ch, "evento-preso")

	require.Eventually(t, func() bool {
		return queueDepth(t, ch, "inventory.purchase-created.dlq") == 1
	}, 10*time.Second, 20*time.Millisecond, "depois do limite de entregas a mensagem sai do laço e vai pra DLQ")
	assert.Equal(t, 0, queueDepth(t, ch, "inventory.purchase-created"))
	assert.LessOrEqual(t, calls.Load(), int32(5))
}
