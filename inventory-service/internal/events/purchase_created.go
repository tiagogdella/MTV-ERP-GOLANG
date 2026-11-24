// Package events transforma eventos de outros serviços em operações de estoque.
package events

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"google.golang.org/protobuf/proto"

	"go.opentelemetry.io/otel/trace"

	"mtv-erp/inventory-service/internal/db"
	"mtv-erp/inventory-service/internal/interceptors"
	"mtv-erp/inventory-service/internal/messaging"
	purchasingv1 "mtv-erp/inventory-service/internal/pb/purchasing/v1"
)

const (
	PurchaseCreatedRoutingKey = "purchase.created"
	lotOrigin                 = "compra"
)

type LotCreator interface {
	CreateManyWithEntries(lots []db.Lot, origin string) (int, error)
}

// PurchaseCreatedHandler cria os lotes de uma compra a partir do evento
// PurchaseCreated, todos numa transação. Idempotente: itens que já têm lote
// (reentrega, ou lote criado pelo CreateLot síncrono) são ignorados.
type PurchaseCreatedHandler struct {
	lots LotCreator
}

func NewPurchaseCreatedHandler(lots LotCreator) *PurchaseCreatedHandler {
	return &PurchaseCreatedHandler{lots: lots}
}

func (h *PurchaseCreatedHandler) Handle(ctx context.Context, body []byte) error {
	var event purchasingv1.PurchaseCreated
	if err := proto.Unmarshal(body, &event); err != nil {
		return messaging.Permanent(fmt.Errorf("payload não é um PurchaseCreated válido: %w", err))
	}

	lots, err := lotsFromEvent(&event)
	if err != nil {
		return messaging.Permanent(fmt.Errorf("evento %q inválido: %w", event.GetEventId(), err))
	}

	created, err := h.lots.CreateManyWithEntries(lots, lotOrigin)
	if err != nil {
		return fmt.Errorf("falha ao criar lotes do evento %s: %w", event.EventId, err)
	}

	slog.InfoContext(ctx, "evento PurchaseCreated processado",
		"request_id", interceptors.RequestIDFromContext(ctx),
		"trace_id", trace.SpanContextFromContext(ctx).TraceID().String(),
		"event_id", event.EventId,
		"purchase_id", event.PurchaseId,
		"lots_created", created,
		"lots_already_existing", len(lots)-created,
	)
	return nil
}

func lotsFromEvent(event *purchasingv1.PurchaseCreated) ([]db.Lot, error) {
	if _, err := uuid.Parse(event.EventId); err != nil {
		return nil, fmt.Errorf("event_id %q não é um UUID válido", event.EventId)
	}
	if _, err := uuid.Parse(event.PurchaseId); err != nil {
		return nil, fmt.Errorf("purchase_id %q não é um UUID válido", event.PurchaseId)
	}
	receivedAt, err := time.Parse("2006-01-02", event.ReceivedAt)
	if err != nil {
		return nil, fmt.Errorf("received_at %q inválido, esperado AAAA-MM-DD", event.ReceivedAt)
	}
	if len(event.Items) == 0 {
		return nil, errors.New("evento sem itens")
	}

	lots := make([]db.Lot, 0, len(event.Items))
	seen := make(map[string]bool, len(event.Items))
	for i, item := range event.Items {
		prefix := fmt.Sprintf("item %d", i+1)
		if _, err := uuid.Parse(item.PurchaseItemId); err != nil {
			return nil, fmt.Errorf("%s: purchase_item_id %q não é um UUID válido", prefix, item.PurchaseItemId)
		}
		if seen[item.PurchaseItemId] {
			return nil, fmt.Errorf("%s: purchase_item_id %s repetido no evento", prefix, item.PurchaseItemId)
		}
		seen[item.PurchaseItemId] = true
		if _, err := uuid.Parse(item.ProductId); err != nil {
			return nil, fmt.Errorf("%s: product_id %q não é um UUID válido", prefix, item.ProductId)
		}
		if strings.TrimSpace(item.Harvest) == "" {
			return nil, fmt.Errorf("%s: harvest é obrigatório", prefix)
		}
		quantity, err := decimal.NewFromString(item.QuantityKg)
		if err != nil {
			return nil, fmt.Errorf("%s: quantity_kg %q não é um número válido", prefix, item.QuantityKg)
		}
		if err := db.ValidateQuantityKg(quantity); err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}

		lots = append(lots, db.Lot{
			ProductID:      item.ProductId,
			PurchaseItemID: item.PurchaseItemId,
			Safra:          item.Harvest,
			QuantityKg:     quantity,
			ReceivedAt:     receivedAt,
		})
	}
	return lots, nil
}
