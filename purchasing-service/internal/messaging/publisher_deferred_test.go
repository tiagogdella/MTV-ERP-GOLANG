package messaging

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeferredPublisher_CloseWithoutConnecting(t *testing.T) {
	p := NewDeferredPublisher("amqp://guest:guest@127.0.0.1:1/", testExchange)

	assert.NoError(t, p.Close())
}

func TestDeferredPublisher_BrokerDownReturnsErrorEveryTime(t *testing.T) {
	p := NewDeferredPublisher("amqp://guest:guest@127.0.0.1:1/", testExchange)
	t.Cleanup(func() { p.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	for range 2 {
		err := p.Publish(ctx, "e1", "purchase.created", []byte("x"))
		require.Error(t, err, "broker fora não pode virar sucesso")
	}
}

func TestDeferredPublisher_PublishAfterCloseFails(t *testing.T) {
	p := NewDeferredPublisher("amqp://guest:guest@127.0.0.1:1/", testExchange)
	require.NoError(t, p.Close())

	err := p.Publish(context.Background(), "e1", "purchase.created", []byte("x"))

	require.ErrorIs(t, err, ErrPublisherClosed)
}

func TestDeferredPublisher_ConnectsOnFirstPublish(t *testing.T) {
	url := setupBroker(t)
	ch := bindQueue(t, url, "inventory.purchase-created", "purchase.created")
	p := NewDeferredPublisher(url, PurchasingExchange)
	t.Cleanup(func() { p.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	require.NoError(t, p.Publish(ctx, "e1", "purchase.created", []byte("x")))

	msg, ok, err := ch.Get("inventory.purchase-created", true)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "e1", msg.MessageId)
}

// Dial ignora o ctx do Publish: com broker que aceita TCP mas não responde,
// o relay fica preso até o dialTimeout (5s) mesmo com PublishTimeout menor.
func TestDeferredPublisher_DialRespectsContext(t *testing.T) {
	p := NewDeferredPublisher("amqp://guest:guest@10.255.255.1:5672/", testExchange)
	t.Cleanup(func() { p.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := p.Publish(ctx, "e1", "purchase.created", []byte("x"))

	require.Error(t, err)
	assert.Less(t, time.Since(start), 2*time.Second, "Publish deveria respeitar o deadline do ctx também na conexão")
}
