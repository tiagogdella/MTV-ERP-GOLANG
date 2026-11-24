#!/usr/bin/env sh
# Gera/completa o .env do docker compose local com segredos aleatórios (itens 9.1, 9.5, 10.3).
# Só ACRESCENTA as variáveis que faltam — nunca troca um valor existente (trocar senha de
# banco exige 'docker compose down -v', porque o Postgres guarda a senha no volume).
# Rodar na raiz do repositório.
set -eu

umask 077
touch .env

has() { grep -q "^$1=" .env; }
add() {
  if has "$1"; then return; fi
  printf '%s=%s\n' "$1" "$2" >> .env
  echo "  + $1"
}
rand() { openssl rand -hex "$1"; }

echo "Completando .env:"
add AUTH_DB_PASSWORD "$(rand 16)"
add CATALOG_DB_PASSWORD "$(rand 16)"
add INVENTORY_DB_PASSWORD "$(rand 16)"
add PURCHASING_DB_PASSWORD "$(rand 16)"
add RABBITMQ_USER mtv
add RABBITMQ_PASSWORD "$(rand 16)"
add JWT_SECRET "$(rand 32)"

# Par de chaves Ed25519 dos tokens de serviço: privada (seed, 32 bytes) só no auth,
# pública nos serviços que verificam. Gerados juntos.
if ! has SERVICE_TOKEN_PRIVATE_KEY || ! has SERVICE_TOKEN_PUBLIC_KEY; then
  sed -i.bak '/^SERVICE_TOKEN_PRIVATE_KEY=/d; /^SERVICE_TOKEN_PUBLIC_KEY=/d' .env && rm -f .env.bak
  pem=$(openssl genpkey -algorithm ed25519)
  add SERVICE_TOKEN_PRIVATE_KEY "$(printf '%s\n' "$pem" | openssl pkey -outform DER | tail -c 32 | base64)"
  add SERVICE_TOKEN_PUBLIC_KEY "$(printf '%s\n' "$pem" | openssl pkey -pubout -outform DER | tail -c 32 | base64)"
fi
add GATEWAY_CLIENT_SECRET "$(rand 24)"
add PURCHASING_CLIENT_SECRET "$(rand 24)"

echo "Pronto (.env com permissão 600)."
