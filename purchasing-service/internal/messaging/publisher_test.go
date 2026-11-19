package messaging

import (
	"context"
	"errors"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/rabbitmq"
)

const testExchange = "purchasing.events"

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

func bindQueue(t *testing.T, url, queue, routingKey string) *amqp.Channel {
	t.Helper()
	conn, err := amqp.Dial(url)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	ch, err := conn.Channel()
	require.NoError(t, err)
	require.NoError(t, ch.ExchangeDeclare(testExchange, "topic", true, false, false, false, nil))
	_, err = ch.QueueDeclare(queue, true, false, false, false, nil)
	require.NoError(t, err)
	require.NoError(t, ch.QueueBind(queue, routingKey, testExchange, false, nil))
	return ch
}

func TestPublisher_PublishDeliversPersistentMessage(t *testing.T) {
	url := setupBroker(t)
	ch := bindQueue(t, url, "inventory.purchase-created", "purchase.created")

	publisher, err := NewPublisher(url, testExchange)
	require.NoError(t, err)
	t.Cleanup(func() { publisher.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, publisher.Publish(ctx, "evento-1", "purchase.created", []byte{0x0a, 0x01, 0x00}))

	msg, ok, err := ch.Get("inventory.purchase-created", true)
	require.NoError(t, err)
	require.True(t, ok, "a mensagem deveria estar na fila")
	assert.Equal(t, []byte{0x0a, 0x01, 0x00}, msg.Body)
	assert.Equal(t, "evento-1", msg.MessageId)
	assert.Equal(t, "purchase.created", msg.Type)
	assert.Equal(t, ContentTypeProtobuf, msg.ContentType)
	assert.Equal(t, uint8(amqp.Persistent), msg.DeliveryMode)
}

func TestPublisher_PublishWithoutQueueIsUnroutable(t *testing.T) {
	url := setupBroker(t)

	publisher, err := NewPublisher(url, testExchange)
	require.NoError(t, err)
	t.Cleanup(func() { publisher.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = publisher.Publish(ctx, "evento-perdido", "purchase.created", []byte("x"))

	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrUnroutable))

	// O canal continua utilizável depois do return.
	bindQueue(t, url, "inventory.purchase-created", "purchase.created")
	require.NoError(t, publisher.Publish(ctx, "evento-2", "purchase.created", []byte("y")))
}

func TestPublisher_ReconnectsAfterConnectionLoss(t *testing.T) {
	url := setupBroker(t)
	ch := bindQueue(t, url, "inventory.purchase-created", "purchase.created")

	publisher, err := NewPublisher(url, testExchange)
	require.NoError(t, err)
	t.Cleanup(func() { publisher.Close() })

	require.NoError(t, publisher.conn.Close())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, publisher.Publish(ctx, "evento-3", "purchase.created", []byte("z")))

	_, ok, err := ch.Get("inventory.purchase-created", true)
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestNewPublisher_BrokerUnavailable(t *testing.T) {
	_, err := NewPublisher("amqp://guest:guest@127.0.0.1:1/", testExchange)
	require.Error(t, err)
}
