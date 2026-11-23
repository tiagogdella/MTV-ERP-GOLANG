-- Dados de DEMO local (docker compose). Não é migration e não roda em produção.
-- Usuários: admin@mtv.com.br / admin123 e operador@mtv.com.br / admin123 (hash bcrypt, custo 10).
INSERT INTO users (email, password_hash, role) VALUES
    ('admin@mtv.com.br',    '$2a$10$ok.nnfx7EukHFu5JqflE9u4LX/.aemBt19erXU5FuhwYuUWm8g1d.', 'admin'),
    ('operador@mtv.com.br', '$2a$10$ok.nnfx7EukHFu5JqflE9u4LX/.aemBt19erXU5FuhwYuUWm8g1d.', 'operador')
ON CONFLICT (email) DO NOTHING;
