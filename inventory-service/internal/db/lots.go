package db

import (
	"log/slog"
	"sort"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type LotRepository struct {
	db *gorm.DB
}

func NewLotsRepository(db *gorm.DB) *LotRepository {
	return &LotRepository{db: db}
}

func (l *LotRepository) Create(lot *Lot) error {
	return l.db.Create(lot).Error
}

func (l *LotRepository) FindByID(id string) (*Lot, error) {
	var lot Lot
	err := l.db.Where("id = ?", id).First(&lot).Error
	if err != nil {
		return nil, err
	}
	return &lot, nil
}

func (l *LotRepository) ListByProduct(productID string) ([]Lot, error) {
	var lots []Lot
	err := l.db.Where("product_id = ?", productID).Find(&lots).Error
	return lots, err
}

// CreateWithEntry cria o lote e a movimentação de entrada. É idempotente por
// purchase_item_id: se o item já tem lote, preenche `lot` com o existente e
// retorna created=false, sem criar outra entrada.
func (l *LotRepository) CreateWithEntry(lot *Lot, origin string) (bool, error) {
	var created bool
	err := l.db.Transaction(func(tx *gorm.DB) error {
		var err error
		created, err = createWithEntryTx(tx, lot, origin)
		return err
	})
	return created, err
}

// CreateManyWithEntries cria, numa transação só, os lotes que ainda não
// existem (por purchase_item_id) com as entradas. Retorna quantos foram criados.
func (l *LotRepository) CreateManyWithEntries(lots []Lot, origin string) (int, error) {
	created := 0
	err := l.db.Transaction(func(tx *gorm.DB) error {
		created = 0
		// Ordem fixa de inserção: duas transações com os mesmos itens em ordem
		// diferente travariam uma à outra (deadlock) na constraint UNIQUE.
		order := make([]int, len(lots))
		for i := range order {
			order[i] = i
		}
		sort.Slice(order, func(a, b int) bool {
			return lots[order[a]].PurchaseItemID < lots[order[b]].PurchaseItemID
		})
		for _, i := range order {
			ok, err := createWithEntryTx(tx, &lots[i], origin)
			if err != nil {
				return err
			}
			if ok {
				created++
			}
		}
		return nil
	})
	return created, err
}

func createWithEntryTx(tx *gorm.DB, lot *Lot, origin string) (bool, error) {
	if err := ValidateQuantityKg(lot.QuantityKg); err != nil {
		return false, err
	}

	result := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "purchase_item_id"}},
		DoNothing: true,
	}).Create(lot)
	if result.Error != nil {
		return false, result.Error
	}

	if result.RowsAffected == 0 {
		var existing Lot
		if err := tx.Where("purchase_item_id = ?", lot.PurchaseItemID).First(&existing).Error; err != nil {
			return false, err
		}
		if existing.ProductID != lot.ProductID || !existing.QuantityKg.Equal(lot.QuantityKg) {
			slog.Warn("item de compra já tem lote com dados diferentes; mantido o lote existente",
				"purchase_item_id", lot.PurchaseItemID,
				"lot_id", existing.ID,
				"existing_product_id", existing.ProductID, "received_product_id", lot.ProductID,
				"existing_quantity_kg", existing.QuantityKg.String(), "received_quantity_kg", lot.QuantityKg.String(),
			)
		}
		*lot = existing
		return false, nil
	}

	entry := &StockMovement{
		LotID:      lot.ID,
		Type:       "entrada",
		QuantityKg: lot.QuantityKg,
		OccurredAt: lot.ReceivedAt,
		Origin:     origin,
	}
	return true, tx.Create(entry).Error
}

type LotBalance struct {
	Lot       Lot `gorm:"embedded"`
	BalanceKg decimal.Decimal
}

func (l *LotRepository) ListByProductWithBalance(productID string) ([]LotBalance, error) {
	var result []LotBalance
	err := l.db.Table("lots").
		Select("lots.*, COALESCE(SUM(stock_movements.quantity_kg), 0) AS balance_kg").
		Joins("LEFT JOIN stock_movements ON stock_movements.lot_id = lots.id").
		Where("lots.product_id = ?", productID).
		Group("lots.id").
		Order("lots.received_at").
		Scan(&result).Error
	return result, err
}
