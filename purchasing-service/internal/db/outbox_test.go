package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
	"gorm.io/gorm"
)

func startTestPostgres(t *testing.T) string {
	t.Helper()
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:16",
		postgres.WithDatabase("purchasing"),
		postgres.WithUsername("purchasing_service"),
		postgres.WithPassword("senha_teste"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30*time.Second),
		),
	)
	require.NoError(t, err, "failed to start a docker Postgres container")
	t.Cleanup(func() { pgContainer.Terminate(ctx) })

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	return connStr
}

func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	connStr := startTestPostgres(t)

	m, err := migrate.New("file://../../migrations", connStr)
	require.NoError(t, err)
	require.NoError(t, m.Up())

	database, err := Connect(connStr)
	require.NoError(t, err)
	return database
}

func newOutboxEvent(createdAt time.Time) OutboxEvent {
	return OutboxEvent{
		ID:        uuid.NewString(),
		EventType: "purchase.created",
		Payload:   []byte{0x0a, 0x00, 0xff},
		CreatedAt: createdAt,
	}
}

func validPurchase() (*Purchase, []PurchaseItem, *OutboxEvent) {
	purchase := &Purchase{
		ID:            uuid.NewString(),
		SupplierID:    uuid.NewString(),
		InvoiceNumber: "123",
		InvoiceDate:   time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC),
		InvoiceValue:  decimal.NewFromInt(1000),
	}
	items := []PurchaseItem{
		{ID: uuid.NewString(), ProductID: uuid.NewString(), UnitID: uuid.NewString(), Safra: "11/2026", Quantity: decimal.NewFromInt(10)},
		{ID: uuid.NewString(), ProductID: uuid.NewString(), UnitID: uuid.NewString(), Safra: "11/2026", Quantity: decimal.NewFromInt(5)},
	}
	event := newOutboxEvent(time.Time{})
	return purchase, items, &event
}

func countRows(t *testing.T, database *gorm.DB, model any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, database.Model(model).Count(&n).Error)
	return n
}

func TestMigrations_UpDownUp(t *testing.T) {
	connStr := startTestPostgres(t)

	m, err := migrate.New("file://../../migrations", connStr)
	require.NoError(t, err)
	require.NoError(t, m.Up(), "primeiro up")
	require.NoError(t, m.Down(), "down completo")
	require.NoError(t, m.Up(), "segundo up")

	version, dirty, err := m.Version()
	require.NoError(t, err)
	assert.False(t, dirty)
	assert.Equal(t, uint(4), version, "atualize ao criar uma migration nova")

	require.NoError(t, m.Steps(-1), "down só da última")
	require.NoError(t, m.Steps(1), "up de novo da última")
}

func TestOutboxRepository_FetchUnpublishedOrderAndLimit(t *testing.T) {
	database := setupTestDB(t)
	repo := NewOutboxRepository(database)

	base := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	newest := newOutboxEvent(base.Add(3 * time.Minute))
	oldest := newOutboxEvent(base.Add(1 * time.Minute))
	middle := newOutboxEvent(base.Add(2 * time.Minute))
	publishedAt := base
	alreadyPublished := newOutboxEvent(base)
	alreadyPublished.PublishedAt = &publishedAt

	// Inseridos fora de ordem de propósito.
	for _, e := range []OutboxEvent{newest, alreadyPublished, oldest, middle} {
		e := e
		require.NoError(t, database.Create(&e).Error)
	}

	events, err := repo.FetchUnpublished(2)
	require.NoError(t, err)
	require.Len(t, events, 2)
	assert.Equal(t, oldest.ID, events[0].ID)
	assert.Equal(t, middle.ID, events[1].ID)
	assert.Equal(t, oldest.Payload, events[0].Payload, "payload binário precisa voltar intacto")

	events, err = repo.FetchUnpublished(10)
	require.NoError(t, err)
	require.Len(t, events, 3, "evento já publicado não pode voltar")
	assert.Equal(t, newest.ID, events[2].ID)
}

func TestOutboxRepository_FetchUnpublishedNonPositiveLimit(t *testing.T) {
	database := setupTestDB(t)
	repo := NewOutboxRepository(database)

	for i := 0; i < 3; i++ {
		e := newOutboxEvent(time.Now())
		require.NoError(t, database.Create(&e).Error)
	}

	tests := []struct {
		name  string
		limit int
	}{
		{"limite zero", 0},
		{"limite negativo", -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events, err := repo.FetchUnpublished(tt.limit)
			if err == nil {
				assert.LessOrEqual(t, len(events), 0, "limite %d não pode trazer a outbox inteira (veio %d)", tt.limit, len(events))
			}
		})
	}
}

func TestOutboxRepository_MarkPublished(t *testing.T) {
	database := setupTestDB(t)
	repo := NewOutboxRepository(database)

	e := newOutboxEvent(time.Now())
	require.NoError(t, database.Create(&e).Error)
	other := newOutboxEvent(time.Now())
	require.NoError(t, database.Create(&other).Error)

	require.NoError(t, repo.MarkPublished(e.ID))

	var stored OutboxEvent
	require.NoError(t, database.First(&stored, "id = ?", e.ID).Error)
	require.NotNil(t, stored.PublishedAt)

	var untouched OutboxEvent
	require.NoError(t, database.First(&untouched, "id = ?", other.ID).Error)
	assert.Nil(t, untouched.PublishedAt, "marcar um evento não pode marcar outro")

	t.Run("id inexistente", func(t *testing.T) {
		// Comportamento atual: silencioso (nil). Registrado aqui para ficar explícito.
		assert.NoError(t, repo.MarkPublished(uuid.NewString()))
	})

	t.Run("id que não é uuid", func(t *testing.T) {
		assert.Error(t, repo.MarkPublished("nao-e-uuid"))
	})

	t.Run("marcar duas vezes mantém o primeiro published_at", func(t *testing.T) {
		time.Sleep(10 * time.Millisecond)
		require.NoError(t, repo.MarkPublished(e.ID), "segunda marcação não pode dar erro (at-least-once)")

		var again OutboxEvent
		require.NoError(t, database.First(&again, "id = ?", e.ID).Error)
		require.NotNil(t, again.PublishedAt)
		assert.True(t, stored.PublishedAt.Equal(*again.PublishedAt),
			"published_at foi sobrescrito: %v -> %v", *stored.PublishedAt, *again.PublishedAt)
	})
}

func TestPurchaseRepository_CreateAtomic(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(p *Purchase, items []PurchaseItem, e *OutboxEvent)
		wantOK bool
	}{
		{"compra válida", func(p *Purchase, items []PurchaseItem, e *OutboxEvent) {}, true},
		{"segundo item com product_id inválido", func(p *Purchase, items []PurchaseItem, e *OutboxEvent) { items[1].ProductID = "nao-e-uuid" }, false},
		{"evento com id inválido", func(p *Purchase, items []PurchaseItem, e *OutboxEvent) { e.ID = "nao-e-uuid" }, false},
		{"evento sem payload", func(p *Purchase, items []PurchaseItem, e *OutboxEvent) { e.Payload = nil }, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database := setupTestDB(t)
			repo := NewPurchaseRepository(database)

			purchase, items, event := validPurchase()
			tt.mutate(purchase, items, event)

			err := repo.Create(purchase, items, event)

			if tt.wantOK {
				require.NoError(t, err)
				assert.EqualValues(t, 1, countRows(t, database, &Purchase{}))
				assert.EqualValues(t, 2, countRows(t, database, &PurchaseItem{}))
				assert.EqualValues(t, 1, countRows(t, database, &OutboxEvent{}))
				return
			}
			require.Error(t, err)
			assert.EqualValues(t, 0, countRows(t, database, &Purchase{}), "compra não pode ficar sem evento")
			assert.EqualValues(t, 0, countRows(t, database, &PurchaseItem{}))
			assert.EqualValues(t, 0, countRows(t, database, &OutboxEvent{}))
		})
	}
}

func TestPurchaseRepository_CreateDuplicateEventID(t *testing.T) {
	database := setupTestDB(t)
	repo := NewPurchaseRepository(database)

	p1, items1, e1 := validPurchase()
	require.NoError(t, repo.Create(p1, items1, e1))

	p2, items2, e2 := validPurchase()
	p2.InvoiceNumber = "456"
	e2.ID = e1.ID

	err := repo.Create(p2, items2, e2)
	require.Error(t, err)
	assert.True(t, errors.Is(err, gorm.ErrDuplicatedKey))
	assert.EqualValues(t, 1, countRows(t, database, &Purchase{}), "a segunda compra tinha que voltar atrás")
	assert.EqualValues(t, 2, countRows(t, database, &PurchaseItem{}))
}
