package db

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func startPostgres(t *testing.T) string {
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
	return connStr
}

func TestCreateWithEntry_ExistingLotIsReturnedComplete(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)

	first := newLot(uuid.NewString())
	first.QuantityKg = decimal.RequireFromString("1500.2500")
	_, err := repo.CreateWithEntry(&first, "compra")
	require.NoError(t, err)

	second := Lot{PurchaseItemID: first.PurchaseItemID, ProductID: first.ProductID, Safra: first.Safra, QuantityKg: first.QuantityKg, ReceivedAt: first.ReceivedAt}
	created, err := repo.CreateWithEntry(&second, "compra")
	require.NoError(t, err)
	require.False(t, created)

	assert.Equal(t, first.ID, second.ID)
	assert.Equal(t, first.ProductID, second.ProductID)
	assert.Equal(t, first.Safra, second.Safra)
	assert.True(t, first.QuantityKg.Equal(second.QuantityKg))
	assert.Equal(t, "2026-11-03", second.ReceivedAt.Format("2006-01-02"))
}

// Mesmo purchase_item_id com produto e quantidade diferentes: hoje o lote
// existente é devolvido em silêncio (sem erro). O teste documenta isso.
func TestCreateWithEntry_DivergentDataForSamePurchaseItemIsSilentlyIgnored(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)

	first := newLot(uuid.NewString())
	_, err := repo.CreateWithEntry(&first, "compra")
	require.NoError(t, err)

	divergent := newLot(uuid.NewString()) // outro produto
	divergent.PurchaseItemID = first.PurchaseItemID
	divergent.QuantityKg = decimal.NewFromInt(999)
	created, err := repo.CreateWithEntry(&divergent, "compra")

	require.NoError(t, err, "divergência não gera erro (comportamento atual)")
	assert.False(t, created)
	assert.Equal(t, first.ProductID, divergent.ProductID, "o chamador recebe o lote antigo, com outro produto")
	assert.True(t, decimal.NewFromInt(300).Equal(divergent.QuantityKg))
}

func TestCreateWithEntry_ConcurrentSamePurchaseItemCreatesOneLot(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)
	base := newLot(uuid.NewString())

	const workers = 10
	var wg sync.WaitGroup
	ids := make([]string, workers)
	createdFlags := make([]bool, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			lot := base
			createdFlags[i], errs[i] = repo.CreateWithEntry(&lot, "compra")
			ids[i] = lot.ID
		}(i)
	}
	wg.Wait()

	createdCount := 0
	for i := 0; i < workers; i++ {
		require.NoError(t, errs[i])
		assert.Equal(t, ids[0], ids[i], "todos recebem o mesmo lote")
		if createdFlags[i] {
			createdCount++
		}
	}
	assert.Equal(t, 1, createdCount, "só uma chamada cria")

	var lots int64
	require.NoError(t, database.Model(&Lot{}).Count(&lots).Error)
	assert.Equal(t, int64(1), lots)
	assert.Equal(t, int64(1), countMovements(t, database, ids[0]), "uma entrada só")
}

func TestCreateManyWithEntries_ConcurrentSameBatchCreatesOnce(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)
	productID := uuid.NewString()
	batch := []Lot{newLot(productID), newLot(productID), newLot(productID)}

	const workers = 5
	var wg sync.WaitGroup
	total := make([]int, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			copyBatch := append([]Lot(nil), batch...)
			total[i], errs[i] = repo.CreateManyWithEntries(copyBatch, "compra")
		}(i)
	}
	wg.Wait()

	sum := 0
	for i := 0; i < workers; i++ {
		require.NoError(t, errs[i])
		sum += total[i]
	}
	assert.Equal(t, 3, sum, "cada item vira um lote, somando todos os consumidores")

	var lots, movements int64
	require.NoError(t, database.Model(&Lot{}).Count(&lots).Error)
	require.NoError(t, database.Model(&StockMovement{}).Count(&movements).Error)
	assert.Equal(t, int64(3), lots)
	assert.Equal(t, int64(3), movements)
}

// Dois lotes com os mesmos itens em ordem invertida, ao mesmo tempo: pode dar
// deadlock no Postgres (um lado aborta). Aceitável se nunca duplicar, porque o
// consumidor trata como transitório e tenta de novo. O teste registra quantos
// deadlocks ocorreram e exige que não haja duplicata.
func TestCreateManyWithEntries_ReversedOrderConcurrentNeverDuplicates(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)
	productID := uuid.NewString()

	failures := 0
	const rounds = 20
	for r := 0; r < rounds; r++ {
		a, b := newLot(productID), newLot(productID)
		var wg sync.WaitGroup
		var errA, errB error
		wg.Add(2)
		go func() { defer wg.Done(); _, errA = repo.CreateManyWithEntries([]Lot{a, b}, "compra") }()
		go func() { defer wg.Done(); _, errB = repo.CreateManyWithEntries([]Lot{b, a}, "compra") }()
		wg.Wait()
		if errA != nil || errB != nil {
			failures++
			t.Logf("rodada %d: erroA=%v erroB=%v", r, errA, errB)
		}
	}
	t.Logf("%d de %d rodadas com erro (deadlock esperado como transitório)", failures, rounds)

	var dup int64
	require.NoError(t, database.Raw(`SELECT count(*) FROM (SELECT purchase_item_id FROM lots GROUP BY purchase_item_id HAVING count(*) > 1) d`).Scan(&dup).Error)
	assert.Zero(t, dup)
	var orphanLots int64
	require.NoError(t, database.Raw(`SELECT count(*) FROM lots l WHERE (SELECT count(*) FROM stock_movements m WHERE m.lot_id = l.id) <> 1`).Scan(&orphanLots).Error)
	assert.Zero(t, orphanLots, "todo lote tem exatamente uma entrada")
}

// numeric(12,4): quantidade com mais de 4 casas é arredondada pelo Postgres.
// 0,00001 kg vira lote de 0 kg — viola "quantidade > 0".
func TestCreateWithEntry_QuantityBelowColumnScaleIsNotStoredAsZero(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)

	lot := newLot(uuid.NewString())
	lot.QuantityKg = decimal.RequireFromString("0.00001")
	_, err := repo.CreateWithEntry(&lot, "compra")
	if err != nil {
		return // rejeitar também é aceitável
	}

	var stored Lot
	require.NoError(t, database.First(&stored, "id = ?", lot.ID).Error)
	assert.True(t, stored.QuantityKg.IsPositive(), "lote gravado com quantidade %s kg", stored.QuantityKg)
}

func TestCreateWithEntry_QuantityAboveColumnPrecisionFails(t *testing.T) {
	database := setupTestDB(t)
	repo := NewLotsRepository(database)

	lot := newLot(uuid.NewString())
	lot.QuantityKg = decimal.RequireFromString("100000000") // 10^8 não cabe em numeric(12,4)
	_, err := repo.CreateWithEntry(&lot, "compra")

	require.Error(t, err, "o banco rejeita (numeric field overflow) — erro de dado, não de infraestrutura")
}

func TestMigration000004_UpDownUp(t *testing.T) {
	connStr := startPostgres(t)
	m, err := migrate.New("file://../../migrations", connStr)
	require.NoError(t, err)

	require.NoError(t, m.Up())
	require.NoError(t, m.Steps(-1))
	v, dirty, err := m.Version()
	require.NoError(t, err)
	assert.Equal(t, uint(3), v)
	assert.False(t, dirty)
	require.NoError(t, m.Up())
	v, _, err = m.Version()
	require.NoError(t, err)
	assert.Equal(t, uint(4), v)
}

// Documenta: se o banco já tem dois lotes para o mesmo purchase_item_id, a
// 000004 falha e o golang-migrate deixa a versão 4 "dirty" (exige `force`).
func TestMigration000004_FailsWithPreexistingDuplicates(t *testing.T) {
	connStr := startPostgres(t)
	m, err := migrate.New("file://../../migrations", connStr)
	require.NoError(t, err)
	require.NoError(t, m.Migrate(3))

	database, err := Connect(connStr)
	require.NoError(t, err)
	item := uuid.NewString()
	for i := 0; i < 2; i++ {
		lot := newLot(uuid.NewString())
		lot.PurchaseItemID = item
		require.NoError(t, database.Create(&lot).Error)
	}

	err = m.Up()
	require.Error(t, err)
	assert.False(t, errors.Is(err, migrate.ErrNoChange))
	v, dirty, verr := m.Version()
	require.NoError(t, verr)
	t.Logf("erro: %v; versão=%d dirty=%v", err, v, dirty)
	assert.True(t, dirty, "migration falha e deixa o banco dirty")
}
