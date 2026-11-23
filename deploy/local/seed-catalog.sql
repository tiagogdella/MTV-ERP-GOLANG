-- Dados de DEMO local (docker compose). Unidades e produtos já vêm da migration 000003;
-- aqui só fornecedores, que não têm tela no front. Idempotente (pode rodar a cada subida).
INSERT INTO suppliers (name, document, address)
SELECT v.name, v.document, v.address
FROM (VALUES
    ('Cooperativa Arrozeira do Sul', '12.345.678/0001-90', 'Rod. BR-101, km 330, Tubarão/SC'),
    ('Granja Santa Clara',           '98.765.432/0001-10', 'Estrada Geral, s/n, Jaguaruna/SC')
) AS v(name, document, address)
WHERE NOT EXISTS (SELECT 1 FROM suppliers s WHERE s.document = v.document);
