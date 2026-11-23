package events

import (
	"context"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/modules/rabbitmq"
	"github.com/testcontainers/testcontainers-go/wait"
	"gorm.io/gorm"

	"mtv-erp/inventory-service/internal/db"
	"mtv-erp/inventory-service/internal/messaging"
)

// Quantidades que passam na validação do handler mas não cabem em
// numeric(12,4): o erro do banco é de dado (vai falhar sempre), então deveria
// ser permanente (DLQ). Hoje viram erro transitório e voltam pra fila para sempre,
// ou (escala) são arredondadas para 0 kg.
func TestHandle_QuantityOutsideColumnRangeIsPermanent(t *testing.T) {
	cases := []struct {
		name     string
		quantity string
	}{
		{"mais de 8 dígitos inteiros (overflow numeric(12,4))", "100000000"},
		{"mais de 4 casas decimais que arredonda para zero", "0.00001"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeLotCreator{}
			event := validEvent()
			event.Items[0].QuantityKg = tc.quantity

			err := NewPurchaseCreatedHandler(repo).Handle(context.Background(), marshal(t, event))

			require.Error(t, err)
			assert.True(t, messaging.IsPermanent(err))
		})
	}
}

func TestHandle_BoundaryQuantitiesAreAccepted(t *testing.T) {
	cases := []struct {
		name     string
		quantity string
	}{
		{"máximo de numeric(12,4)", "99999999.9999"},
		{"mínimo positivo de numeric(12,4)", "0.0001"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeLotCreator{}
			event := validEvent()
			event.Items[0].QuantityKg = tc.quantity

			err := NewPurchaseCreatedHandler(repo).Handle(context.Background(), marshal(t, event))

			require.NoError(t, err)
			assert.True(t, decimal.RequireFromString(tc.quantity).Equal(repo.lots[0].QuantityKg))
		})
	}
}

func TestHandle_InvalidCalendarDateIsPermanent(t *testing.T) {
	repo := &fakeLotCreator{}
	event := validEvent()
	event.ReceivedAt = "2026-02-30"

	err := NewPurchaseCreatedHandler(repo).Handle(context.Background(), marshal(t, event))

	require.Error(t, err)
	assert.True(t, messaging.IsPermanent(err))
}

func TestHandle_EmptyBodyIsPermanent(t *testing.T) {
	// Corpo vazio é um protobuf válido (todos os campos zerados).
	err := NewPurchaseCreatedHandler(&fakeLotCreator{}).Handle(context.Background(), nil)

	require.Error(t, err)
	assert.True(t, messaging.IsPermanent(err))
}

// ---- ponta a ponta: RabbitMQ + Postgres reais, bytes reais do protobuf ----

func setupPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:16",
		postgres.WithDatabase("inventory"),
		postgres.WithUsername("inventory_service"),
		postgres.WithPassword("senha_teste"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(30*time.Second),
		),
	)
	require.NoError(t, err, "failed to start a docker Postgres container")
	t.Cleanup(func() { pg.Terminate(ctx) })
	connStr, err := pg.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	m, err := migrate.New("file://../../migrations", connStr)
	require.NoError(t, err)
	require.NoError(t, m.Up())
	database, err := db.Connect(connStr)
	require.NoError(t, err)
	return database
}

func setupRabbit(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	c, err := rabbitmq.Run(ctx, "rabbitmq:3.13-management")
	require.NoError(t, err, "failed to start a docker RabbitMQ container")
	t.Cleanup(func() { c.Terminate(ctx) })
	url, err := c.AmqpURL(ctx)
	require.NoError(t, err)
	return url
}

func runConsumer(t *testing.T, url string, database *gorm.DB) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	consumer := messaging.NewConsumer(messaging.ConsumerConfig{
		URL:                url,
		Exchange:           "purchasing.events",
		RoutingKey:         PurchaseCreatedRoutingKey,
		Queue:              "inventory.purchase-created",
		DeadLetterExchange: "inventory.dlx",
		DeadLetterQueue:    "inventory.purchase-created.dlq",
		Prefetch:           10,
		RetryDelay:         100 * time.Millisecond,
	}, NewPurchaseCreatedHandler(db.NewLotsRepository(database)).Handle)
	go func() { consumer.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func amqpChannel(t *testing.T, url string) *amqp.Channel {
	t.Helper()
	conn, err := amqp.Dial(url)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	ch, err := conn.Channel()
	require.NoError(t, err)
	return ch
}

func depth(ch *amqp.Channel, queue string) int {
	q, err := ch.QueueDeclarePassive(queue, true, false, false, false, nil)
	if err != nil {
		return -1
	}
	return q.Messages
}

// Publica como o relay do purchasing publica (persistente, protobuf, message_id = event_id).
func publishEvent(t *testing.T, ch *amqp.Channel, eventID string, body []byte) {
	t.Helper()
	require.NoError(t, ch.PublishWithContext(context.Background(), "purchasing.events", PurchaseCreatedRoutingKey, true, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent,
		ContentType:  "application/x-protobuf",
		MessageId:    eventID,
		Type:         PurchaseCreatedRoutingKey,
		Body:         body,
	}))
}

func TestPurchaseCreated_EndToEndIsIdempotent(t *testing.T) {
	database := setupPostgres(t)
	url := setupRabbit(t)
	runConsumer(t, url, database)

	ch := amqpChannel(t, url)
	require.Eventually(t, func() bool { return depth(amqpChannel(t, url), "inventory.purchase-created") >= 0 }, 15*time.Second, 50*time.Millisecond)

	event := validEvent()
	body := marshal(t, event)
	publishEvent(t, ch, event.EventId, body)
	publishEvent(t, ch, event.EventId, body) // reentrega do relay (at-least-once)

	require.Eventually(t, func() bool {
		return depth(ch, "inventory.purchase-created") == 0
	}, 10*time.Second, 50*time.Millisecond)
	time.Sleep(300 * time.Millisecond) // deixa o ack da segunda cópia terminar

	var lots []db.Lot
	require.NoError(t, database.Order("safra desc").Find(&lots).Error)
	require.Len(t, lots, 2, "um lote por item, mesmo com evento duplicado")
	for _, item := range event.Items {
		var lot db.Lot
		require.NoError(t, database.First(&lot, "purchase_item_id = ?", item.PurchaseItemId).Error)
		assert.Equal(t, item.ProductId, lot.ProductID)
		assert.Equal(t, item.Harvest, lot.Safra)
		assert.True(t, decimal.RequireFromString(item.QuantityKg).Equal(lot.QuantityKg))
		assert.Equal(t, "2026-11-03", lot.ReceivedAt.Format("2006-01-02"))

		var movements []db.StockMovement
		require.NoError(t, database.Find(&movements, "lot_id = ?", lot.ID).Error)
		require.Len(t, movements, 1, "uma entrada por lote")
		assert.Equal(t, "entrada", movements[0].Type)
		assert.Equal(t, "compra", movements[0].Origin)
		assert.True(t, lot.QuantityKg.Equal(movements[0].QuantityKg))
	}
	assert.Equal(t, 0, depth(ch, "inventory.purchase-created.dlq"))
}

func TestPurchaseCreated_EndToEndInvalidEventGoesToDLQ(t *testing.T) {
	database := setupPostgres(t)
	url := setupRabbit(t)
	runConsumer(t, url, database)
	ch := amqpChannel(t, url)
	require.Eventually(t, func() bool { return depth(amqpChannel(t, url), "inventory.purchase-created") >= 0 }, 15*time.Second, 50*time.Millisecond)

	event := validEvent()
	event.Items[1].QuantityKg = "-5" // um item ruim derruba o evento inteiro
	publishEvent(t, ch, event.EventId, marshal(t, event))

	require.Eventually(t, func() bool { return depth(ch, "inventory.purchase-created.dlq") == 1 }, 10*time.Second, 50*time.Millisecond)
	var lots int64
	require.NoError(t, database.Model(&db.Lot{}).Count(&lots).Error)
	assert.Zero(t, lots, "nenhum lote parcial")
}

// Evento cujo item já tem lote via CreateLot síncrono (transição da parte 6).
func TestPurchaseCreated_EndToEndSkipsLotCreatedBySyncCall(t *testing.T) {
	database := setupPostgres(t)
	url := setupRabbit(t)
	repo := db.NewLotsRepository(database)

	event := validEvent()
	sync := db.Lot{
		ProductID:      event.Items[0].ProductId,
		PurchaseItemID: event.Items[0].PurchaseItemId,
		Safra:          event.Items[0].Harvest,
		QuantityKg:     decimal.RequireFromString(event.Items[0].QuantityKg),
		ReceivedAt:     time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC),
	}
	_, err := repo.CreateWithEntry(&sync, "compra")
	require.NoError(t, err)

	runConsumer(t, url, database)
	ch := amqpChannel(t, url)
	require.Eventually(t, func() bool { return depth(amqpChannel(t, url), "inventory.purchase-created") >= 0 }, 15*time.Second, 50*time.Millisecond)
	publishEvent(t, ch, event.EventId, marshal(t, event))

	require.Eventually(t, func() bool {
		var n int64
		database.Model(&db.Lot{}).Count(&n)
		return n == 2
	}, 10*time.Second, 50*time.Millisecond)
	var movements int64
	require.NoError(t, database.Model(&db.StockMovement{}).Count(&movements).Error)
	assert.Equal(t, int64(2), movements)

	var stored db.Lot
	require.NoError(t, database.First(&stored, "purchase_item_id = ?", event.Items[0].PurchaseItemId).Error)
	assert.Equal(t, sync.ID, stored.ID)
}
