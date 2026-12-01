#!/usr/bin/env sh
# Fase 6 / ADR-0007: com o inventory fora do ar, a compra continua funcionando e o
# lote aparece sozinho quando ele volta. (Na gravação, dá pra fazer a compra pela tela.)
set -eu
. deploy/local/demo/lib.sh
T=$(login admin@mtv.com.br)

titulo "Estoque antes";                          estoque "$T"
titulo "Derrubando o inventory";                 docker compose stop inventory-service >/dev/null 2>&1; echo "inventory parado"
titulo "Lançando compra com o inventory fora";   echo "HTTP $(compra "$T" "$(nf)")"
sleep 5
titulo "Fila no RabbitMQ (mensagem esperando)"
docker compose exec -T rabbitmq rabbitmqctl -q list_queues name messages consumers | grep -v dlq
titulo "Religando o inventory";                  docker compose start inventory-service >/dev/null 2>&1; sleep 6
titulo "Estoque depois (lote criado sozinho)";   estoque "$T"
