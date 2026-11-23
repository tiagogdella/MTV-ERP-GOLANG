-- Um item de compra gera exatamente um lote (ADR-0006). A constraint é a chave
-- de idempotência do consumidor do evento PurchaseCreated (ADR-0007 §5).
ALTER TABLE lots ADD CONSTRAINT lots_purchase_item_id_key UNIQUE (purchase_item_id);
