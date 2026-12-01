#!/usr/bin/env sh
# Itens 7.1–7.3: aponta o gateway para um ViaCEP que não existe e mostra retry →
# circuito abrindo → resposta imediata com fallback. No fim, volta ao ViaCEP real.
set -eu
. deploy/local/demo/lib.sh

titulo "Gateway apontando para um ViaCEP fora do ar"
VIACEP_BASE_URL=http://viacep-fora docker compose up -d --wait api-gateway >/dev/null 2>&1
T=$(login admin@mtv.com.br)
for i in 1 2 3 4; do
  curl -s -o /dev/null -w "  consulta $i: HTTP %{http_code} em %{time_total}s\n" "$API/addresses/88010000" -H "Authorization: Bearer $T"
done
titulo "O que o gateway registrou"
docker compose logs --no-log-prefix --since 1m api-gateway 2>&1 |
  grep -E "tentando de novo|mudou de estado|circuito" | python3 -c '
import sys,json
for l in sys.stdin:
    d=json.loads(l); print("  ", d["level"], d["msg"], d.get("attempt",""), d.get("from",""), "->" if d.get("to") else "", d.get("to",""))'
curl -s "$API/addresses/88010000" -H "Authorization: Bearer $T"; echo

titulo "Voltando ao ViaCEP real"
docker compose up -d --wait api-gateway >/dev/null 2>&1; echo "  ok"
