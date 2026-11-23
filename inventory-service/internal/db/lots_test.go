package db

import (
	"context"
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

func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:16",
		postgres.WithDatabase("inventory"),
		postgres.WithUsername("inventory_service"),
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

	m, err := migrate.New("file://../../migrations", connStr)
	require.NoError(t, err)
	require.NoError(t, m.Up())

	database, err := Connect(connStr)
	require.NoError(t, err)
	return database
}

func newLot(productID string) Lot {
	return Lot{
		ProductID:      productID,
		PurchaseItemID: uuid.NewString(),
		Safra:          "11/2026",
		QuantityKg:     decimal.NewFromInt(300),
		ReceivedAt:     time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC),
	}
}

func countMovements(t *testing.T, database *gorm.DB, lotID string) int64 {
	t.Helper()
	var count int64
	require.NoError(t, database.Model(&StockMovement{}).Where("lot_id = ?", lotID).Count(&count).Error)
	return count
}

func TestCreateManyWithEntries_IsIdempotentByPurchaseItem(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)
	productID := uuid.NewString()
	lots := []Lot{newLot(productID), newLot(productID)}

	created, err := repo.CreateManyWithEntries(lots, "compra")
	require.NoError(t, err)
	assert.Equal(t, 2, created)
	firstID := lots[0].ID
	require.NotEmpty(t, firstID)

	again := []Lot{lots[0], lots[1]}
	again[0].ID, again[1].ID = "", ""
	created, err = repo.CreateManyWithEntries(again, "compra")
	require.NoError(t, err)
	assert.Equal(t, 0, created, "reentrega não cria lote de novo")
	assert.Equal(t, firstID, again[0].ID, "devolve o lote existente")

	var total int64
	require.NoError(t, database.Model(&Lot{}).Count(&total).Error)
	assert.Equal(t, int64(2), total)
	assert.Equal(t, int64(1), countMovements(t, database, firstID), "só uma entrada por lote")
}

func TestCreateManyWithEntries_CreatesOnlyMissingLots(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)
	productID := uuid.NewString()

	existing := newLot(productID)
	created, err := repo.CreateWithEntry(&existing, "compra")
	require.NoError(t, err)
	require.True(t, created)

	batch := []Lot{existing, newLot(productID)}
	batch[0].ID = ""
	count, err := repo.CreateManyWithEntries(batch, "compra")

	require.NoError(t, err)
	assert.Equal(t, 1, count)
	assert.Equal(t, existing.ID, batch[0].ID)
	assert.Equal(t, int64(1), countMovements(t, database, existing.ID))
	assert.Equal(t, int64(1), countMovements(t, database, batch[1].ID))
}

func TestCreateManyWithEntries_RollsBackWholeBatchOnError(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)
	productID := uuid.NewString()

	bad := newLot(productID)
	bad.ProductID = "nao-e-uuid"
	_, err := repo.CreateManyWithEntries([]Lot{newLot(productID), bad}, "compra")
	require.Error(t, err)

	var lots, movements int64
	require.NoError(t, database.Model(&Lot{}).Count(&lots).Error)
	require.NoError(t, database.Model(&StockMovement{}).Count(&movements).Error)
	assert.Zero(t, lots, "nenhum lote da compra fica gravado pela metade")
	assert.Zero(t, movements)
}

func TestCreateWithEntry_DuplicateReturnsExistingLot(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)

	first := newLot(uuid.NewString())
	created, err := repo.CreateWithEntry(&first, "compra")
	require.NoError(t, err)
	require.True(t, created)

	second := first
	second.ID = ""
	created, err = repo.CreateWithEntry(&second, "compra")
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, first.ID, second.ID)
	assert.Equal(t, int64(1), countMovements(t, database, first.ID))
}
