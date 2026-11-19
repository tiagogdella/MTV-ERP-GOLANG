package service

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
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"mtv-erp/purchasing-service/internal/db"
	catalogv1 "mtv-erp/purchasing-service/internal/pb/catalog/v1"
	inventoryv1 "mtv-erp/purchasing-service/internal/pb/inventory/v1"
	purchasingv1 "mtv-erp/purchasing-service/internal/pb/purchasing/v1"
)

func setupTestService(t *testing.T) (*PurchaseService, *fakeCatalogClient, *fakeInventoryClient, *db.OutboxRepository) {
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

	purchaseRepo := db.NewPurchaseRepository(database)
	outboxRepo := db.NewOutboxRepository(database)
	catalogClient := &fakeCatalogClient{}
	inventoryClient := &fakeInventoryClient{}
	svc := NewPurchaseService(purchaseRepo, catalogClient, inventoryClient)

	return svc, catalogClient, inventoryClient, outboxRepo
}

func TestCreatePurchase_Success(t *testing.T) {
	svc, catalogClient, inventoryClient, outboxRepo := setupTestService(t)
	ctx := context.Background()

	supplierID := uuid.NewString()
	productID := uuid.NewString()
	unitID := uuid.NewString()
	lotID := uuid.NewString()

	catalogClient.On("GetSupplier", mock.Anything, mock.Anything).Return(&catalogv1.GetSupplierResponse{
		Supplier: &catalogv1.Supplier{Id: supplierID, Name: "Fornecedor Teste", Active: true},
	}, nil)

	catalogClient.On("GetProduct", mock.Anything, mock.Anything).Return(&catalogv1.GetProductResponse{
		Product: &catalogv1.Product{Id: productID, Name: "Arroz tipo 1", Active: true},
	}, nil)

	catalogClient.On("ConvertToKg", mock.Anything, mock.Anything).Return(&catalogv1.ConvertToKgResponse{
		Kg: "300",
	}, nil)

	inventoryClient.On("CreateLot", mock.Anything, mock.Anything).Return(&inventoryv1.CreateLotResponse{
		Lot: &inventoryv1.Lot{Id: lotID, ProductId: productID},
	}, nil)

	input := CreatePurchaseInput{
		SupplierID:    supplierID,
		InvoiceNumber: "001",
		InvoiceDate:   time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC),
		InvoiceValue:  decimal.NewFromInt(1000),
		Items: []CreatePurchaseItemInput{
			{
				ProductID: productID,
				UnitID:    unitID,
				Safra:     "11/2026",
				Quantity:  decimal.NewFromInt(10),
			},
		},
	}

	result, err := svc.CreatePurchase(ctx, input)

	require.NoError(t, err)
	assert.NotEmpty(t, result.Purchase.ID)
	assert.Equal(t, "001", result.Purchase.InvoiceNumber)
	require.Len(t, result.Items, 1)
	assert.Equal(t, lotID, result.Items[0].LotID)
	assert.NotEmpty(t, result.Items[0].Item.ID)

	_, err = svc.CreatePurchase(ctx, input)
	assert.Equal(t, codes.AlreadyExists, status.Code(err))

	events, err := outboxRepo.FetchUnpublished(10)
	require.NoError(t, err)
	require.Len(t, events, 1, "a nota duplicada não pode gerar evento")
	assert.Equal(t, "purchase.created", events[0].EventType)

	var published purchasingv1.PurchaseCreated
	require.NoError(t, proto.Unmarshal(events[0].Payload, &published))
	assert.Equal(t, events[0].ID, published.EventId)
	assert.Equal(t, result.Purchase.ID, published.PurchaseId)
	assert.Equal(t, "2026-09-28", published.ReceivedAt)
	require.Len(t, published.Items, 1)
	assert.Equal(t, result.Items[0].Item.ID, published.Items[0].PurchaseItemId)
	assert.Equal(t, productID, published.Items[0].ProductId)
	assert.Equal(t, "11/2026", published.Items[0].Harvest)
	assert.Equal(t, "300", published.Items[0].QuantityKg)

	require.NoError(t, outboxRepo.MarkPublished(events[0].ID))
	events, err = outboxRepo.FetchUnpublished(10)
	require.NoError(t, err)
	assert.Empty(t, events)

	catalogClient.AssertExpectations(t)
	inventoryClient.AssertExpectations(t)
}

func TestCreatePurchase_SupplierNotFound(t *testing.T) {
	svc, catalogClient, _, _ := setupTestService(t)
	ctx := context.Background()

	catalogClient.On("GetSupplier", mock.Anything, mock.Anything).Return(nil, status.Error(codes.NotFound, "fornecedor não encontrado"))

	_, err := svc.CreatePurchase(ctx, CreatePurchaseInput{
		SupplierID:    "supplier-inexistente",
		InvoiceNumber: "002",
		InvoiceDate:   time.Now(),
		InvoiceValue:  decimal.NewFromInt(500),
		Items: []CreatePurchaseItemInput{
			{ProductID: "product-1", UnitID: "unit-1", Safra: "11/2026", Quantity: decimal.NewFromInt(5)},
		},
	})

	require.Error(t, err)
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
}

func TestValidatePurchaseInput(t *testing.T) {
	valid := func() CreatePurchaseInput {
		return CreatePurchaseInput{
			InvoiceNumber: "1",
			InvoiceValue:  decimal.NewFromInt(100),
			Items:         []CreatePurchaseItemInput{{Safra: "11/2026", Quantity: decimal.NewFromInt(1)}},
		}
	}

	tests := []struct {
		name     string
		mutate   func(in *CreatePurchaseInput)
		wantCode codes.Code
	}{
		{"compra válida", func(in *CreatePurchaseInput) {}, codes.OK},
		{"sem número da nota", func(in *CreatePurchaseInput) { in.InvoiceNumber = "  " }, codes.InvalidArgument},
		{"número da nota com zeros à esquerda", func(in *CreatePurchaseInput) { in.InvoiceNumber = "000123" }, codes.OK},
		{"número da nota com letras", func(in *CreatePurchaseInput) { in.InvoiceNumber = "nf-1" }, codes.InvalidArgument},
		{"número da nota com 10 dígitos", func(in *CreatePurchaseInput) { in.InvoiceNumber = "1234567890" }, codes.InvalidArgument},
		{"número da nota entre aspas", func(in *CreatePurchaseInput) { in.InvoiceNumber = `" "` }, codes.InvalidArgument},
		{"valor zero", func(in *CreatePurchaseInput) { in.InvoiceValue = decimal.Zero }, codes.InvalidArgument},
		{"sem itens", func(in *CreatePurchaseInput) { in.Items = nil }, codes.InvalidArgument},
		{"item sem safra", func(in *CreatePurchaseInput) { in.Items[0].Safra = "" }, codes.InvalidArgument},
		{"safra com ano de 2 dígitos", func(in *CreatePurchaseInput) { in.Items[0].Safra = "11/26" }, codes.InvalidArgument},
		{"safra sem zero no mês", func(in *CreatePurchaseInput) { in.Items[0].Safra = "1/2026" }, codes.InvalidArgument},
		{"safra com mês 13", func(in *CreatePurchaseInput) { in.Items[0].Safra = "13/2026" }, codes.InvalidArgument},
		{"item com quantidade negativa", func(in *CreatePurchaseInput) { in.Items[0].Quantity = decimal.NewFromInt(-1) }, codes.InvalidArgument},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := valid()
			tt.mutate(&in)
			assert.Equal(t, tt.wantCode, status.Code(validatePurchaseInput(in)))
		})
	}
}

func TestCreatePurchase_NonExistentProduct(t *testing.T) {
	ctx := context.Background()
	catalogClient := &fakeCatalogClient{}
	svc := NewPurchaseService(nil, catalogClient, &fakeInventoryClient{})

	catalogClient.On("GetSupplier", mock.Anything, mock.Anything).Return(&catalogv1.GetSupplierResponse{Supplier: &catalogv1.Supplier{Id: "s"}}, nil)
	catalogClient.On("GetProduct", mock.Anything, mock.Anything).Return(&catalogv1.GetProductResponse{Product: &catalogv1.Product{Id: "p"}}, nil).Once()
	catalogClient.On("ConvertToKg", mock.Anything, mock.Anything).Return(&catalogv1.ConvertToKgResponse{Kg: "300"}, nil).Once()
	catalogClient.On("GetProduct", mock.Anything, mock.Anything).Return(nil, status.Error(codes.NotFound, `produto "x" não encontrado`)).Once()

	_, err := svc.CreatePurchase(ctx, CreatePurchaseInput{
		SupplierID:    "s",
		InvoiceNumber: "3",
		InvoiceDate:   time.Now(),
		InvoiceValue:  decimal.NewFromInt(500),
		Items: []CreatePurchaseItemInput{
			{ProductID: "p", UnitID: "u", Safra: "11/2026", Quantity: decimal.NewFromInt(10)},
			{ProductID: "x", UnitID: "u", Safra: "11/2026", Quantity: decimal.NewFromInt(5)},
		},
	})

	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	assert.Equal(t, `item 2: produto "x" não encontrado`, status.Convert(err).Message())
	catalogClient.AssertExpectations(t)
}
