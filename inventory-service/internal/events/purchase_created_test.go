package events

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"mtv-erp/inventory-service/internal/db"
	"mtv-erp/inventory-service/internal/messaging"
	purchasingv1 "mtv-erp/inventory-service/internal/pb/purchasing/v1"
)

type fakeLotCreator struct {
	lots   []db.Lot
	origin string
	err    error
}

func (f *fakeLotCreator) CreateManyWithEntries(lots []db.Lot, origin string) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.lots, f.origin = lots, origin
	return len(lots), nil
}

func validEvent() *purchasingv1.PurchaseCreated {
	return &purchasingv1.PurchaseCreated{
		EventId:    uuid.NewString(),
		OccurredAt: timestamppb.Now(),
		PurchaseId: uuid.NewString(),
		ReceivedAt: "2026-11-03",
		Items: []*purchasingv1.PurchaseCreatedItem{
			{PurchaseItemId: uuid.NewString(), ProductId: uuid.NewString(), Harvest: "11/2026", QuantityKg: "300"},
			{PurchaseItemId: uuid.NewString(), ProductId: uuid.NewString(), Harvest: "10/2026", QuantityKg: "1500.2500"},
		},
	}
}

func marshal(t *testing.T, event *purchasingv1.PurchaseCreated) []byte {
	t.Helper()
	body, err := proto.Marshal(event)
	require.NoError(t, err)
	return body
}

func TestHandle_CreatesOneLotPerItem(t *testing.T) {
	repo := &fakeLotCreator{}
	event := validEvent()

	err := NewPurchaseCreatedHandler(repo).Handle(context.Background(), marshal(t, event))

	require.NoError(t, err)
	require.Len(t, repo.lots, 2)
	assert.Equal(t, "compra", repo.origin)
	for i, item := range event.Items {
		lot := repo.lots[i]
		assert.Equal(t, item.PurchaseItemId, lot.PurchaseItemID)
		assert.Equal(t, item.ProductId, lot.ProductID)
		assert.Equal(t, item.Harvest, lot.Safra)
		assert.True(t, decimal.RequireFromString(item.QuantityKg).Equal(lot.QuantityKg), "quantidade em kg sem perder casas")
		assert.Equal(t, "2026-11-03", lot.ReceivedAt.Format("2006-01-02"))
	}
}

func TestHandle_RepositoryErrorIsTransient(t *testing.T) {
	repo := &fakeLotCreator{err: errors.New("banco fora do ar")}

	err := NewPurchaseCreatedHandler(repo).Handle(context.Background(), marshal(t, validEvent()))

	require.Error(t, err)
	assert.False(t, messaging.IsPermanent(err), "erro de banco deve voltar pra fila, não ir pra DLQ")
}

func TestHandle_InvalidEventsArePermanent(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(e *purchasingv1.PurchaseCreated)
	}{
		{"event_id vazio", func(e *purchasingv1.PurchaseCreated) { e.EventId = "" }},
		{"purchase_id inválido", func(e *purchasingv1.PurchaseCreated) { e.PurchaseId = "compra-1" }},
		{"received_at com hora", func(e *purchasingv1.PurchaseCreated) { e.ReceivedAt = "2026-11-03T00:00:00Z" }},
		{"received_at vazio", func(e *purchasingv1.PurchaseCreated) { e.ReceivedAt = "" }},
		{"sem itens", func(e *purchasingv1.PurchaseCreated) { e.Items = nil }},
		{"purchase_item_id inválido", func(e *purchasingv1.PurchaseCreated) { e.Items[0].PurchaseItemId = "x" }},
		{"purchase_item_id repetido", func(e *purchasingv1.PurchaseCreated) { e.Items[1].PurchaseItemId = e.Items[0].PurchaseItemId }},
		{"product_id inválido", func(e *purchasingv1.PurchaseCreated) { e.Items[0].ProductId = "" }},
		{"safra só com espaços", func(e *purchasingv1.PurchaseCreated) { e.Items[0].Harvest = "  " }},
		{"quantidade não numérica", func(e *purchasingv1.PurchaseCreated) { e.Items[0].QuantityKg = "trezentos" }},
		{"quantidade com vírgula", func(e *purchasingv1.PurchaseCreated) { e.Items[0].QuantityKg = "300,5" }},
		{"quantidade zero", func(e *purchasingv1.PurchaseCreated) { e.Items[0].QuantityKg = "0" }},
		{"quantidade negativa", func(e *purchasingv1.PurchaseCreated) { e.Items[0].QuantityKg = "-1" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeLotCreator{}
			event := validEvent()
			tc.mutate(event)

			err := NewPurchaseCreatedHandler(repo).Handle(context.Background(), marshal(t, event))

			require.Error(t, err)
			assert.True(t, messaging.IsPermanent(err))
			assert.Nil(t, repo.lots, "nenhum lote é criado de evento inválido")
		})
	}
}

func TestHandle_GarbagePayloadIsPermanent(t *testing.T) {
	err := NewPurchaseCreatedHandler(&fakeLotCreator{}).Handle(context.Background(), []byte{0xff, 0xff, 0xff})

	require.Error(t, err)
	assert.True(t, messaging.IsPermanent(err))
}
