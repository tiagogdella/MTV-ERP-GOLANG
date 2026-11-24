-- Contexto de correlação do evento: o request_id da borda (item 8.2) e o
-- traceparent W3C (item 8.4) da requisição que lançou a compra. O relay põe os
-- dois nos headers da mensagem, e o trace continua do outro lado da fila.
ALTER TABLE outbox
    ADD COLUMN request_id  TEXT NOT NULL DEFAULT '',
    ADD COLUMN traceparent TEXT NOT NULL DEFAULT '';
