package db

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
)

// Limites da coluna quantity_kg NUMERIC(12,4): até 8 dígitos inteiros e 4 casas.
// Fora disso o Postgres dá overflow ou arredonda (0.00001 viraria um lote de 0 kg).
var (
	maxQuantityKg = decimal.RequireFromString("99999999.9999")

	ErrInvalidQuantity = errors.New("quantidade em kg inválida")
)

func ValidateQuantityKg(q decimal.Decimal) error {
	if !q.IsPositive() {
		return fmt.Errorf("%w: deve ser maior que zero", ErrInvalidQuantity)
	}
	if !q.Equal(q.Truncate(4)) {
		return fmt.Errorf("%w: no máximo 4 casas decimais (recebido %s)", ErrInvalidQuantity, q.String())
	}
	if q.GreaterThan(maxQuantityKg) {
		return fmt.Errorf("%w: no máximo %s kg (recebido %s)", ErrInvalidQuantity, maxQuantityKg.String(), q.String())
	}
	return nil
}
