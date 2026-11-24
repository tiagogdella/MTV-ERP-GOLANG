#!/usr/bin/env sh
# Gera o .env do docker compose local com segredos aleatórios (itens 9.5/10.3).
# Não sobrescreve um .env existente. Rodar na raiz do repositório.
set -eu

if [ -f .env ]; then
  echo ".env já existe — apague-o se quiser gerar de novo (e rode 'docker compose down -v', porque o Postgres guarda a senha antiga no volume)."
  exit 1
fi

rand() { openssl rand -hex "$1"; }

umask 077
cat > .env <<ENV
AUTH_DB_PASSWORD=$(rand 16)
CATALOG_DB_PASSWORD=$(rand 16)
INVENTORY_DB_PASSWORD=$(rand 16)
PURCHASING_DB_PASSWORD=$(rand 16)
RABBITMQ_USER=mtv
RABBITMQ_PASSWORD=$(rand 16)
JWT_SECRET=$(rand 32)
ENV

echo ".env criado (permissão 600). Senha do RabbitMQ: veja RABBITMQ_PASSWORD no .env."
