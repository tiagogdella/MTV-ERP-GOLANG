package service

import (
	"context"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"

	"mtv-erp/purchasing-service/internal/db"
	catalogv1 "mtv-erp/purchasing-service/internal/pb/catalog/v1"
	inventoryv1 "mtv-erp/purchasing-service/internal/pb/inventory/v1"
	purchasingv1 "mtv-erp/purchasing-service/internal/pb/purchasing/v1"
)

func setupOutboxTestDB(t *testing.T) *gorm.DB {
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

	m, err := migrate.New("file://../../migrations", connStr)
	require.NoError(t, err)
	require.NoError(t, m.Up())

	database, err := db.Connect(connStr)
	require.NoError(t, err)
	return database
}

// Três itens com unidades diferentes; cada unidade converte para um kg diferente.
func multiItemInput() (CreatePurchaseInput, map[string]string) {
	units := []string{uuid.NewString(), uuid.NewString(), uuid.NewString()}
	kgByUnit := map[string]string{units[0]: "300", units[1]: "25.5", units[2]: "1000.0001"}
	return CreatePurchaseInput{
		SupplierID:    uuid.NewString(),
		InvoiceNumber: "77",
		InvoiceDate:   time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		InvoiceValue:  decimal.NewFromInt(5000),
		Items: []CreatePurchaseItemInput{
			{ProductID: uuid.NewString(), UnitID: units[0], Safra: "11/2026", Quantity: decimal.NewFromInt(10)},
			{ProductID: uuid.NewString(), UnitID: units[1], Safra: "10/2026", Quantity: decimal.NewFromInt(1)},
			{ProductID: uuid.NewString(), UnitID: units[2], Safra: "09/2025", Quantity: decimal.NewFromInt(2)},
		},
	}, kgByUnit
}

func mockCatalogOK(c *fakeCatalogClient, kgByUnit map[string]string) {
	c.On("GetSupplier", mock.Anything, mock.Anything).Return(&catalogv1.GetSupplierResponse{Supplier: &catalogv1.Supplier{Id: "s"}}, nil)
	c.On("GetProduct", mock.Anything, mock.Anything).Return(&catalogv1.GetProductResponse{Product: &catalogv1.Product{Id: "p"}}, nil)
	for unit, kg := range kgByUnit {
		unit, kg := unit, kg
		c.On("ConvertToKg", mock.Anything, mock.MatchedBy(func(r *catalogv1.ConvertToKgRequest) bool { return r.UnitId == unit })).
			Return(&catalogv1.ConvertToKgResponse{Kg: kg}, nil)
	}
}

func readOnlyEvent(t *testing.T, database *gorm.DB) *purchasingv1.PurchaseCreated {
	t.Helper()
	events, err := db.NewOutboxRepository(database).FetchUnpublished(10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	var ev purchasingv1.PurchaseCreated
	require.NoError(t, proto.Unmarshal(events[0].Payload, &ev))
	assert.Equal(t, events[0].ID, ev.EventId)
	return &ev
}

func TestCreatePurchase_MultipleItemsEvent(t *testing.T) {
	database := setupOutboxTestDB(t)
	catalogClient := &fakeCatalogClient{}
	inventoryClient := &fakeInventoryClient{}
	svc := NewPurchaseService(db.NewPurchaseRepository(database), catalogClient, inventoryClient)

	input, kgByUnit := multiItemInput()
	mockCatalogOK(catalogClient, kgByUnit)
	inventoryClient.On("CreateLot", mock.Anything, mock.Anything).Return(&inventoryv1.CreateLotResponse{Lot: &inventoryv1.Lot{Id: uuid.NewString()}}, nil)

	result, err := svc.CreatePurchase(context.Background(), input)
	require.NoError(t, err)

	ev := readOnlyEvent(t, database)
	assert.Equal(t, result.Purchase.ID, ev.PurchaseId)
	assert.Equal(t, "2026-11-01", ev.ReceivedAt)
	assert.NotNil(t, ev.OccurredAt)
	require.Len(t, ev.Items, 3)

	var stored []db.PurchaseItem
	require.NoError(t, database.Where("purchase_id = ?", result.Purchase.ID).Find(&stored).Error)
	storedByID := map[string]db.PurchaseItem{}
	for _, s := range stored {
		storedByID[s.ID] = s
	}
	require.Len(t, storedByID, 3)

	for i, in := range input.Items {
		got := ev.Items[i]
		assert.Equal(t, in.ProductID, got.ProductId, "item %d: ordem/produto", i+1)
		assert.Equal(t, in.Safra, got.Harvest, "item %d: safra", i+1)
		assert.Equal(t, decimal.RequireFromString(kgByUnit[in.UnitID]).String(), got.QuantityKg, "item %d: kg do item errado", i+1)
		dbItem, ok := storedByID[got.PurchaseItemId]
		require.True(t, ok, "item %d: purchase_item_id do evento não existe no banco", i+1)
		assert.Equal(t, in.ProductID, dbItem.ProductID, "item %d: purchase_item_id aponta para outro item", i+1)
		assert.Equal(t, result.Items[i].Item.ID, got.PurchaseItemId)
	}
}

func TestCreatePurchase_ItemSaveFailsRollsBack(t *testing.T) {
	database := setupOutboxTestDB(t)
	catalogClient := &fakeCatalogClient{}
	inventoryClient := &fakeInventoryClient{}
	svc := NewPurchaseService(db.NewPurchaseRepository(database), catalogClient, inventoryClient)

	input, kgByUnit := multiItemInput()
	input.Items[2].ProductID = "nao-e-uuid" // o catálogo (fake) aceita, o banco não
	mockCatalogOK(catalogClient, kgByUnit)

	_, err := svc.CreatePurchase(context.Background(), input)
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))

	var purchases, items, events int64
	require.NoError(t, database.Model(&db.Purchase{}).Count(&purchases).Error)
	require.NoError(t, database.Model(&db.PurchaseItem{}).Count(&items).Error)
	require.NoError(t, database.Model(&db.OutboxEvent{}).Count(&events).Error)
	assert.Zero(t, purchases)
	assert.Zero(t, items)
	assert.Zero(t, events, "evento não pode sobrar sem compra")
	inventoryClient.AssertNotCalled(t, "CreateLot", mock.Anything, mock.Anything)
}

// Por desenho (ADR-0007) a compra e o evento já estão commitados quando o CreateLot roda;
// falha no inventory não desfaz nada. Este teste documenta isso e mostra a sobreposição
// de lotes que vai acontecer quando o consumidor entrar com o CreateLot síncrono ainda ativo.
func TestCreatePurchase_CreateLotFailsKeepsPurchaseAndEvent(t *testing.T) {
	database := setupOutboxTestDB(t)
	catalogClient := &fakeCatalogClient{}
	inventoryClient := &fakeInventoryClient{}
	svc := NewPurchaseService(db.NewPurchaseRepository(database), catalogClient, inventoryClient)

	input, kgByUnit := multiItemInput()
	mockCatalogOK(catalogClient, kgByUnit)
	inventoryClient.On("CreateLot", mock.Anything, mock.Anything).Return(&inventoryv1.CreateLotResponse{Lot: &inventoryv1.Lot{Id: uuid.NewString()}}, nil).Once()
	inventoryClient.On("CreateLot", mock.Anything, mock.Anything).Return(nil, status.Error(codes.Unavailable, "inventory fora do ar")).Once()

	_, err := svc.CreatePurchase(context.Background(), input)
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))

	ev := readOnlyEvent(t, database)
	assert.Len(t, ev.Items, 3, "o evento leva todos os itens, inclusive o que já ganhou lote síncrono")
	inventoryClient.AssertNumberOfCalls(t, "CreateLot", 2)

	// Reenviar a mesma nota agora dá AlreadyExists: o usuário não tem como "tentar de novo".
	_, err = svc.CreatePurchase(context.Background(), input)
	assert.Equal(t, codes.AlreadyExists, status.Code(err))
}

func TestCreatePurchase_KgIsRoundedAndLimited(t *testing.T) {
	cases := []struct {
		name     string
		kg       string
		wantKg   string
		wantCode codes.Code
	}{
		{"8 casas arredonda para 4", "77.77777777", "77.7778", codes.OK},
		{"abaixo de 0,0001 kg", "0.00004", "", codes.InvalidArgument},
		{"acima do limite do estoque", "100000000", "", codes.InvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, catalogClient, inventoryClient, outboxRepo := setupTestService(t)
			catalogClient.On("GetSupplier", mock.Anything, mock.Anything).Return(&catalogv1.GetSupplierResponse{Supplier: &catalogv1.Supplier{Id: uuid.NewString(), Active: true}}, nil)
			catalogClient.On("GetProduct", mock.Anything, mock.Anything).Return(&catalogv1.GetProductResponse{Product: &catalogv1.Product{Id: uuid.NewString(), Active: true}}, nil)
			catalogClient.On("ConvertToKg", mock.Anything, mock.Anything).Return(&catalogv1.ConvertToKgResponse{Kg: tc.kg}, nil)
			inventoryClient.On("CreateLot", mock.Anything, mock.Anything).Return(&inventoryv1.CreateLotResponse{Lot: &inventoryv1.Lot{Id: uuid.NewString()}}, nil)

			_, err := svc.CreatePurchase(context.Background(), CreatePurchaseInput{
				SupplierID:    uuid.NewString(),
				InvoiceNumber: "77",
				InvoiceDate:   time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC),
				InvoiceValue:  decimal.NewFromInt(10),
				Items:         []CreatePurchaseItemInput{{ProductID: uuid.NewString(), UnitID: uuid.NewString(), Safra: "11/2026", Quantity: decimal.NewFromInt(1)}},
			})

			assert.Equal(t, tc.wantCode, status.Code(err))
			events, fetchErr := outboxRepo.FetchUnpublished(10)
			require.NoError(t, fetchErr)
			if tc.wantCode != codes.OK {
				assert.Empty(t, events, "compra recusada não gera evento")
				return
			}
			require.Len(t, events, 1)
			var published purchasingv1.PurchaseCreated
			require.NoError(t, proto.Unmarshal(events[0].Payload, &published))
			assert.Equal(t, tc.wantKg, published.Items[0].QuantityKg)
		})
	}
}
