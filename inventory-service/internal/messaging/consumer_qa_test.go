package messaging

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/rabbitmq"
)

func setupBrokerContainer(t *testing.T) (*rabbitmq.RabbitMQContainer, string) {
	t.Helper()
	ctx := context.Background()
	container, err := rabbitmq.Run(ctx, "rabbitmq:3.13-management")
	require.NoError(t, err, "failed to start a docker RabbitMQ container")
	t.Cleanup(func() { container.Terminate(ctx) })
	url, err := container.AmqpURL(ctx)
	require.NoError(t, err)
	return container, url
}

// Desligamento (SIGTERM) durante a espera de retry: a mensagem não pode se
// perder e o consumidor não pode ficar preso o RetryDelay inteiro.
func TestConsumer_ShutdownDuringRetryDelayRequeuesMessage(t *testing.T) {
	url := setupBroker(t)
	cfg := testConfig(url)
	cfg.RetryDelay = time.Minute

	var calls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		NewConsumer(cfg, func(context.Context, []byte) error {
			calls.Add(1)
			return errors.New("banco fora do ar")
		}).Run(ctx)
		close(done)
	}()
	waitTopology(t, url)

	ch := openChannel(t, url)
	publish(t, ch, "evento-1")
	require.Eventually(t, func() bool { return calls.Load() == 1 }, 5*time.Second, 20*time.Millisecond)

	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("consumidor ficou preso no RetryDelay depois do cancelamento")
	}
	require.Eventually(t, func() bool {
		return queueDepth(t, ch, "inventory.purchase-created") == 1
	}, 5*time.Second, 20*time.Millisecond, "a mensagem volta para a fila")
	assert.Equal(t, 0, queueDepth(t, ch, "inventory.purchase-created.dlq"))
}

// Desligamento enquanto o handler processa: o handler termina e a mensagem
// é confirmada (ou reentregue), nunca perdida nem processada pela metade.
func TestConsumer_ShutdownDuringProcessingDoesNotLoseMessage(t *testing.T) {
	url := setupBroker(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var finished atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		NewConsumer(testConfig(url), func(context.Context, []byte) error {
			close(started)
			<-release
			finished.Store(true)
			return nil
		}).Run(ctx)
		close(done)
	}()
	waitTopology(t, url)

	ch := openChannel(t, url)
	publish(t, ch, "evento-1")
	<-started
	cancel()
	close(release)
	<-done

	assert.True(t, finished.Load())
	assert.Equal(t, 0, queueDepth(t, ch, "inventory.purchase-created"), "processada com sucesso e confirmada antes de desconectar")
}

func TestConsumer_PrefetchLimitsUnackedMessages(t *testing.T) {
	url := setupBroker(t)
	cfg := testConfig(url) // Prefetch 5
	release := make(chan struct{})
	startConsumer(t, cfg, func(context.Context, []byte) error { <-release; return nil })
	t.Cleanup(func() { close(release) }) // roda antes do cleanup do consumidor (LIFO)
	waitTopology(t, url)

	ch := openChannel(t, url)
	for i := 0; i < 20; i++ {
		publish(t, ch, "evento")
	}
	require.Eventually(t, func() bool {
		return queueDepth(t, ch, "inventory.purchase-created") == 20-cfg.Prefetch
	}, 5*time.Second, 20*time.Millisecond, "só Prefetch mensagens ficam com o consumidor")
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 20-cfg.Prefetch, queueDepth(t, ch, "inventory.purchase-created"))
}

// Broker derruba a conexão (restart/failover): o consumidor reconecta sozinho.
func TestConsumer_ReconnectsAfterBrokerClosesConnection(t *testing.T) {
	container, url := setupBrokerContainer(t)
	var got atomic.Int32
	startConsumer(t, testConfig(url), func(context.Context, []byte) error { got.Add(1); return nil })
	waitTopology(t, url)

	code, _, err := container.Exec(context.Background(), []string{"rabbitmqctl", "close_all_connections", "teste de reconexão"})
	require.NoError(t, err)
	require.Equal(t, 0, code)

	conn, err := amqp.Dial(url)
	require.NoError(t, err)
	defer conn.Close()
	ch, err := conn.Channel()
	require.NoError(t, err)
	publish(t, ch, "depois-da-queda")

	require.Eventually(t, func() bool { return got.Load() == 1 }, 10*time.Second, 50*time.Millisecond,
		"mensagem publicada depois da queda é consumida após reconexão")
}

// Fila já existe com argumentos diferentes (sem DLX): QueueDeclare devolve
// PRECONDITION_FAILED. Documenta: Run não para, fica tentando a cada RetryDelay
// e nunca consome; só o primeiro erro é logado.
func TestConsumer_QueueDeclaredWithDifferentArgsNeverConsumes(t *testing.T) {
	url := setupBroker(t)
	ch := openChannel(t, url)
	require.NoError(t, ch.ExchangeDeclare("purchasing.events", "topic", true, false, false, false, nil))
	_, err := ch.QueueDeclare("inventory.purchase-created", true, false, false, false, nil)
	require.NoError(t, err)
	require.NoError(t, ch.QueueBind("inventory.purchase-created", "purchase.created", "purchasing.events", false, nil))

	var calls atomic.Int32
	startConsumer(t, testConfig(url), func(context.Context, []byte) error { calls.Add(1); return nil })
	publish(t, ch, "evento-1")

	time.Sleep(1500 * time.Millisecond)
	assert.Zero(t, calls.Load(), "nunca consome com a fila incompatível")
	assert.Equal(t, 1, queueDepth(t, ch, "inventory.purchase-created"))
}

// Pânico no handler: hoje não há recover no consumidor, então o processo
// inteiro cai (e a mensagem, sem ack, volta e derruba de novo após o restart).
// Esperado: o consumidor sobreviver e tratar a mensagem como erro.
func TestConsumer_HandlerPanicDoesNotCrashProcess(t *testing.T) {
	if url := os.Getenv("QA_PANIC_CHILD_URL"); url != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		NewConsumer(testConfig(url), func(context.Context, []byte) error { panic("bug no handler") }).Run(ctx)
		return
	}

	url := setupBroker(t)
	// Declara a topologia antes de subir o processo filho.
	topoCtx, topoCancel := context.WithCancel(context.Background())
	topoDone := make(chan struct{})
	go func() {
		NewConsumer(testConfig(url), func(context.Context, []byte) error { return nil }).Run(topoCtx)
		close(topoDone)
	}()
	waitTopology(t, url)
	topoCancel()
	<-topoDone

	ch := openChannel(t, url)
	publish(t, ch, "evento-que-causa-panico")

	cmd := exec.Command(os.Args[0], "-test.run=^TestConsumer_HandlerPanicDoesNotCrashProcess$")
	cmd.Env = append(os.Environ(), "QA_PANIC_CHILD_URL="+url)
	out, err := cmd.CombinedOutput()

	assert.NoError(t, err, "processo caiu com pânico no handler:\n%s", lastLines(string(out), 5))
	require.Eventually(t, func() bool {
		return queueDepth(t, ch, "inventory.purchase-created") >= 0
	}, 5*time.Second, 50*time.Millisecond)
	t.Logf("mensagens na fila após o filho: %d, na DLQ: %d",
		queueDepth(t, ch, "inventory.purchase-created"), queueDepth(t, ch, "inventory.purchase-created.dlq"))
}

func lastLines(s string, n int) string {
	lines := []rune(s)
	count := 0
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i] == '\n' {
			count++
			if count > n {
				return string(lines[i+1:])
			}
		}
	}
	return s
}
