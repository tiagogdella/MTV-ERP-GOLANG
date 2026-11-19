package messaging

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const edgeQueue = "inventory.purchase-created"

func newTestPublisher(t *testing.T, url string) *Publisher {
	t.Helper()
	p, err := NewPublisher(url, testExchange)
	require.NoError(t, err)
	t.Cleanup(func() { p.Close() })
	return p
}

func ctx5s(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// Um basic.return que sobrou no buffer (ex.: Publish anterior estourou o ctx
// depois do return chegar e antes de drená-lo) não pode contaminar a próxima
// publicação, que foi roteada normalmente.
func TestPublisher_StaleReturnDoesNotLeakIntoNextPublish(t *testing.T) {
	url := setupBroker(t)
	bindQueue(t, url, edgeQueue, "purchase.created")
	p := newTestPublisher(t, url)

	// Simula o return atrasado de um evento anterior que ficou no buffer.
	p.returns <- amqp.Return{MessageId: "evento-antigo", RoutingKey: "purchase.created"}

	err := p.Publish(ctx5s(t), "evento-novo", "purchase.created", []byte("ok"))
	assert.NoError(t, err, "evento roteado não pode falhar por causa de return de outro evento")
}

// Cenário real do vazamento: Publish de evento não roteável com ctx muito curto
// estoura o WaitContext depois de a mensagem sair; o return chega depois e fica
// no buffer. A próxima publicação (roteada) não deveria falhar.
func TestPublisher_TimeoutOnUnroutableDoesNotPoisonNextPublish(t *testing.T) {
	url := setupBroker(t)
	p := newTestPublisher(t, url)

	timedOut := false
	for d := 50 * time.Microsecond; d < 20*time.Millisecond && !timedOut; d += 50 * time.Microsecond {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		err := p.Publish(ctx, "evento-perdido", "sem.fila", []byte("x"))
		cancel()
		if err != nil && strings.Contains(err.Error(), "sem confirmação") && errors.Is(err, context.DeadlineExceeded) {
			timedOut = true
		}
	}
	if !timedOut {
		t.Skip("não foi possível provocar timeout entre publish e confirm nesta máquina")
	}
	time.Sleep(300 * time.Millisecond) // deixa o return/ack atrasados chegarem

	bindQueue(t, url, edgeQueue, "purchase.created")
	err := p.Publish(ctx5s(t), "evento-bom", "purchase.created", []byte("ok"))
	assert.NoError(t, err, "return do evento que estourou o timeout vazou para a publicação seguinte")
}

// Se o canal de returns foi fechado pela biblioteca (canal AMQP fechou logo
// depois do ack), ler dele devolve valor zero imediatamente; isso não pode
// virar ErrUnroutable para uma mensagem que foi confirmada e roteada.
func TestPublisher_ClosedReturnsChannelIsNotUnroutable(t *testing.T) {
	url := setupBroker(t)
	bindQueue(t, url, edgeQueue, "purchase.created")
	p := newTestPublisher(t, url)

	closed := make(chan amqp.Return)
	close(closed)
	p.returns = closed

	err := p.Publish(ctx5s(t), "evento-1", "purchase.created", []byte("ok"))
	assert.False(t, errors.Is(err, ErrUnroutable), "canal de returns fechado foi interpretado como não roteado: %v", err)
}

// Nack do broker (fila cheia com x-overflow=reject-publish) tem que virar erro,
// e não ErrUnroutable (a mensagem foi roteada, só recusada).
func TestPublisher_NackIsError(t *testing.T) {
	url := setupBroker(t)

	conn, err := amqp.Dial(url)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	ch, err := conn.Channel()
	require.NoError(t, err)
	require.NoError(t, ch.ExchangeDeclare(testExchange, "topic", true, false, false, false, nil))
	_, err = ch.QueueDeclare(edgeQueue, true, false, false, false, amqp.Table{
		"x-max-length": int32(0),
		"x-overflow":   "reject-publish",
	})
	require.NoError(t, err)
	require.NoError(t, ch.QueueBind(edgeQueue, "purchase.created", testExchange, false, nil))

	p := newTestPublisher(t, url)
	err = p.Publish(ctx5s(t), "evento-recusado", "purchase.created", []byte("x"))
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrUnroutable))
	assert.Contains(t, err.Error(), "nack")
}

// Só o canal fecha (erro de canal 404: exchange apagada por fora), a conexão
// continua aberta. A publicação que pegou o erro falha; a seguinte reabre canal,
// redeclara a exchange e publica.
func TestPublisher_ReconnectsAfterChannelOnlyClose(t *testing.T) {
	url := setupBroker(t)
	admin := bindQueue(t, url, edgeQueue, "purchase.created")
	p := newTestPublisher(t, url)

	require.NoError(t, admin.ExchangeDelete(testExchange, false, false))

	err := p.Publish(ctx5s(t), "evento-404", "purchase.created", []byte("x"))
	require.Error(t, err, "publicar em exchange inexistente deveria falhar")
	require.Eventually(t, func() bool { return p.ch.IsClosed() }, 2*time.Second, 20*time.Millisecond)
	assert.False(t, p.conn.IsClosed(), "pré-condição: só o canal fechou")

	// Exchange apagada levou o binding junto: ao reabrir, o publisher redeclara a
	// exchange (senão seria 404 de novo) e a mensagem volta como não roteada.
	err = p.Publish(ctx5s(t), "evento-sem-binding", "purchase.created", []byte("y"))
	assert.True(t, errors.Is(err, ErrUnroutable), "esperava ErrUnroutable após reabrir o canal, veio: %v", err)

	bindQueue(t, url, edgeQueue, "purchase.created")
	assert.NoError(t, p.Publish(ctx5s(t), "evento-ok", "purchase.created", []byte("z")))
}

// Publicação concorrente de várias goroutines: todas confirmadas, todas na fila.
func TestPublisher_ConcurrentPublish(t *testing.T) {
	url := setupBroker(t)
	admin := bindQueue(t, url, edgeQueue, "purchase.created")
	p := newTestPublisher(t, url)

	const n = 50
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- p.Publish(ctx5s(t), fmt.Sprintf("evento-%d", i), "purchase.created", []byte("x"))
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		assert.NoError(t, err)
	}

	q, err := admin.QueueDeclarePassive(edgeQueue, true, false, false, false, nil)
	require.NoError(t, err)
	assert.Equal(t, n, q.Messages)
}

// Concorrência misturando roteados e não roteados: cada Publish tem que
// receber o resultado do seu próprio evento.
func TestPublisher_ConcurrentMixedRoutable(t *testing.T) {
	url := setupBroker(t)
	bindQueue(t, url, edgeQueue, "purchase.created")
	p := newTestPublisher(t, url)

	const n = 40
	var wg sync.WaitGroup
	var mu sync.Mutex
	var wrong []string
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := "purchase.created"
			if i%2 == 1 {
				key = "sem.fila"
			}
			err := p.Publish(ctx5s(t), fmt.Sprintf("evento-%d", i), key, []byte("x"))
			gotUnroutable := errors.Is(err, ErrUnroutable)
			if (key == "sem.fila") != gotUnroutable || (key == "purchase.created" && err != nil) {
				mu.Lock()
				wrong = append(wrong, fmt.Sprintf("%s/%s: %v", key, fmt.Sprint(i), err))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	assert.Empty(t, wrong)
}

// ctx já cancelado: falha sem publicar e não deixa o publisher num estado ruim.
func TestPublisher_CanceledContextThenRecovers(t *testing.T) {
	url := setupBroker(t)
	admin := bindQueue(t, url, edgeQueue, "purchase.created")
	p := newTestPublisher(t, url)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := p.Publish(ctx, "evento-cancelado", "purchase.created", []byte("x"))
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.Canceled))

	require.NoError(t, p.Publish(ctx5s(t), "evento-ok", "purchase.created", []byte("y")))
	q, err := admin.QueueDeclarePassive(edgeQueue, true, false, false, false, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, q.Messages, "evento com ctx cancelado não deveria ter sido publicado")
}

// Close duplo não dá pânico nem erro.
func TestPublisher_CloseTwice(t *testing.T) {
	url := setupBroker(t)
	p, err := NewPublisher(url, testExchange)
	require.NoError(t, err)

	assert.NoError(t, p.Close())
	assert.NoError(t, p.Close())
}

// Depois de Close, Publish não deveria reabrir conexão silenciosamente
// (vazaria conexão no desligamento do serviço).
func TestPublisher_PublishAfterCloseFails(t *testing.T) {
	url := setupBroker(t)
	bindQueue(t, url, edgeQueue, "purchase.created")
	p, err := NewPublisher(url, testExchange)
	require.NoError(t, err)
	require.NoError(t, p.Close())

	err = p.Publish(ctx5s(t), "evento-pos-close", "purchase.created", []byte("x"))
	if err == nil {
		p.Close()
	}
	assert.Error(t, err, "Publish depois de Close reabriu a conexão")
}

// Exchange já existente com outro tipo: connect falha e não deixa conexão aberta.
func TestNewPublisher_ExchangeTypeMismatch(t *testing.T) {
	url := setupBroker(t)
	conn, err := amqp.Dial(url)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	ch, err := conn.Channel()
	require.NoError(t, err)
	require.NoError(t, ch.ExchangeDeclare(testExchange, "direct", true, false, false, false, nil))

	_, err = NewPublisher(url, testExchange)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "falha ao declarar exchange")
}
