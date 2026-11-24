package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"gorm.io/gorm"

	"mtv-erp/purchasing-service/internal/db"
	"mtv-erp/purchasing-service/internal/interceptors"
	catalogv1 "mtv-erp/purchasing-service/internal/pb/catalog/v1"
	purchasingv1 "mtv-erp/purchasing-service/internal/pb/purchasing/v1"
)

var (
	invoiceNumberPattern = regexp.MustCompile(`^\d{1,9}$`)
	harvestPattern       = regexp.MustCompile(`^(0[1-9]|1[0-2])/\d{4}$`)
)

const purchaseCreatedEventType = "purchase.created"

// Limite da coluna quantity_kg NUMERIC(12,4) dos lotes no inventory.
var maxQuantityKg = decimal.RequireFromString("99999999.9999")

// PurchaseService não fala mais com o inventory: o lote é criado de forma
// assíncrona a partir do evento PurchaseCreated gravado na outbox (ADR-0007).
type PurchaseService struct {
	purchaseRepo  *db.PurchaseRepository
	catalogClient catalogv1.CatalogServiceClient
}

func NewPurchaseService(purchaseRepo *db.PurchaseRepository, catalogClient catalogv1.CatalogServiceClient) *PurchaseService {
	return &PurchaseService{
		purchaseRepo:  purchaseRepo,
		catalogClient: catalogClient,
	}
}

type CreatePurchaseItemInput struct {
	ProductID string
	UnitID    string
	Safra     string
	Quantity  decimal.Decimal
}

type CreatePurchaseInput struct {
	SupplierID    string
	InvoiceNumber string
	InvoiceDate   time.Time
	InvoiceValue  decimal.Decimal
	Items         []CreatePurchaseItemInput
}

type CreatePurchaseItemResult struct {
	Item db.PurchaseItem
}

type CreatePurchaseResult struct {
	Purchase db.Purchase
	Items    []CreatePurchaseItemResult
}

func (s *PurchaseService) CreatePurchase(ctx context.Context, input CreatePurchaseInput) (*CreatePurchaseResult, error) {
	if err := validatePurchaseInput(input); err != nil {
		return nil, err
	}

	if _, err := s.catalogClient.GetSupplier(ctx, &catalogv1.GetSupplierRequest{Id: input.SupplierID}); err != nil {
		return nil, translateCatalogError(err, "")
	}

	purchase := &db.Purchase{
		ID:            uuid.NewString(), // NOVO
		SupplierID:    input.SupplierID,
		InvoiceNumber: input.InvoiceNumber,
		InvoiceDate:   input.InvoiceDate,
		InvoiceValue:  input.InvoiceValue,
	}

	items := make([]db.PurchaseItem, 0, len(input.Items))
	kgByItem := make([]decimal.Decimal, 0, len(input.Items))

	for i, itemInput := range input.Items {
		prefix := fmt.Sprintf("item %d: ", i+1)

		if _, err := s.catalogClient.GetProduct(ctx, &catalogv1.GetProductRequest{Id: itemInput.ProductID}); err != nil {
			return nil, translateCatalogError(err, prefix)
		}

		convResp, err := s.catalogClient.ConvertToKg(ctx, &catalogv1.ConvertToKgRequest{
			UnitId:   itemInput.UnitID,
			Quantity: itemInput.Quantity.String(),
		})
		if err != nil {
			return nil, translateCatalogError(err, prefix)
		}

		kg, err := decimal.NewFromString(convResp.Kg)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "%skg convertido inválido: %v", prefix, err)
		}
		// O estoque guarda kg em NUMERIC(12,4). Quantidade × fator pode ter até 8
		// casas: arredonda aqui, explicitamente (0,1 g), em vez de deixar o banco
		// do inventory arredondar ou recusar o evento depois da compra gravada.
		kg = kg.Round(4)
		if !kg.IsPositive() {
			return nil, status.Errorf(codes.InvalidArgument, "%squantidade convertida dá menos de 0,0001 kg", prefix)
		}
		if kg.GreaterThan(maxQuantityKg) {
			return nil, status.Errorf(codes.InvalidArgument, "%squantidade convertida (%s kg) passa do limite de %s kg por item", prefix, kg.String(), maxQuantityKg.String())
		}

		items = append(items, db.PurchaseItem{
			ID:        uuid.NewString(), // NOVO
			ProductID: itemInput.ProductID,
			UnitID:    itemInput.UnitID,
			Safra:     itemInput.Safra,
			Quantity:  itemInput.Quantity,
		})
		kgByItem = append(kgByItem, kg)
	}

	event, err := buildPurchaseCreatedEvent(ctx, purchase, items, kgByItem) // NOVO
	if err != nil {                                                         // NOVO
		return nil, status.Errorf(codes.Internal, "falha ao montar o evento da compra: %v", err) // NOVO
	} // NOVO

	if err := s.purchaseRepo.Create(purchase, items, event); err != nil { // NOVO: passa o event
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return nil, status.Errorf(codes.AlreadyExists, "a nota fiscal %q já foi lançada para este fornecedor", input.InvoiceNumber)
		}
		return nil, status.Errorf(codes.Internal, "falha ao salvar compra: %v", err)
	}

	// A compra é um fato consumado neste ponto (ADR-0008); o lote nasce alguns
	// instantes depois, quando o inventory consumir o evento (consistência eventual).
	result := &CreatePurchaseResult{
		Purchase: *purchase,
		Items:    make([]CreatePurchaseItemResult, 0, len(items)),
	}
	for _, item := range items {
		result.Items = append(result.Items, CreatePurchaseItemResult{Item: item})
	}

	return result, nil
}

func validatePurchaseInput(in CreatePurchaseInput) error {
	if strings.TrimSpace(in.InvoiceNumber) == "" {
		return status.Error(codes.InvalidArgument, "número da nota fiscal é obrigatório")
	}
	if !in.InvoiceValue.IsPositive() {
		return status.Error(codes.InvalidArgument, "valor da nota fiscal deve ser maior que zero")
	}
	if len(in.Items) == 0 {
		return status.Error(codes.InvalidArgument, "a compra precisa de pelo menos um item")
	}
	if !invoiceNumberPattern.MatchString(in.InvoiceNumber) {
		return status.Error(codes.InvalidArgument, "número da nota fiscal deve ter só dígitos (até 9)")
	}
	for i, item := range in.Items {
		if strings.TrimSpace(item.Safra) == "" {
			return status.Errorf(codes.InvalidArgument, "item %d: safra é obrigatória", i+1)
		}
		if !harvestPattern.MatchString(item.Safra) {
			return status.Errorf(codes.InvalidArgument, "item %d: safra deve estar no formato MM/AAAA (ex.: 11/2026)", i+1)
		}
		if !item.Quantity.IsPositive() {
			return status.Errorf(codes.InvalidArgument, "item %d: quantidade deve ser maior que zero", i+1)
		}
	}
	return nil
}

func translateCatalogError(err error, prefix string) error {
	st := status.Convert(err)
	switch st.Code() {
	case codes.NotFound:
		return status.Error(codes.FailedPrecondition, prefix+st.Message())
	case codes.InvalidArgument:
		return status.Error(codes.InvalidArgument, prefix+st.Message())
	case codes.Unavailable:
		return status.Error(codes.Unavailable, "catálogo indisponível no momento")
	case codes.DeadlineExceeded:
		return status.Error(codes.DeadlineExceeded, "catálogo não respondeu a tempo")
	default:
		return status.Errorf(codes.Internal, "%serro ao consultar o catálogo: %s", prefix, st.Message())
	}
}

func buildPurchaseCreatedEvent(ctx context.Context, purchase *db.Purchase, items []db.PurchaseItem, kgByItem []decimal.Decimal) (*db.OutboxEvent, error) {
	eventItems := make([]*purchasingv1.PurchaseCreatedItem, 0, len(items))
	for i, item := range items {
		eventItems = append(eventItems, &purchasingv1.PurchaseCreatedItem{
			PurchaseItemId: item.ID,
			ProductId:      item.ProductID,
			Harvest:        item.Safra,
			QuantityKg:     kgByItem[i].String(),
		})
	}

	event := &purchasingv1.PurchaseCreated{
		EventId:    uuid.NewString(),
		OccurredAt: timestamppb.Now(),
		PurchaseId: purchase.ID,
		ReceivedAt: purchase.InvoiceDate.Format("2006-01-02"),
		Items:      eventItems,
	}

	payload, err := proto.Marshal(event)
	if err != nil {
		return nil, err
	}

	// Guarda a correlação da requisição que lançou a compra (itens 8.2 e 8.4):
	// o relay roda depois, em outra goroutine, e precisa disso para continuar o trace.
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)

	return &db.OutboxEvent{
		ID:          event.EventId,
		EventType:   purchaseCreatedEventType,
		Payload:     payload,
		RequestID:   interceptors.RequestIDFromContext(ctx),
		Traceparent: carrier.Get("traceparent"),
	}, nil
}
