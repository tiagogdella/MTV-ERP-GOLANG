#!/usr/bin/env sh
# Itens 8.2 e 8.4: o mesmo request ID nos logs de todos os serviços e um único trace no Jaeger.
set -eu
. deploy/local/demo/lib.sh
T=$(login admin@mtv.com.br)
RID="video-$(nf)"

titulo "Compra com X-Request-Id: $RID";  echo "HTTP $(compra "$T" "$(nf)" "$RID")"
sleep 5
titulo "Logs de TODOS os serviços com esse ID"
docker compose logs --no-log-prefix api-gateway purchasing-service catalog-service inventory-service auth-service 2>&1 |
  grep "$RID" | python3 -c '
import sys,json
for l in sys.stdin:
    d=json.loads(l)
    quem=d.get("method","").split("/")[-1] or d.get("route") or d.get("msg")
    caller=d.get("caller") or "-"; trace=(d.get("trace_id") or "")[:16]
    print("  %-20s %-35s trace=%s" % (caller, quem, trace))'
TRACE=$(docker compose logs --no-log-prefix inventory-service 2>&1 | grep "$RID" | tail -1 |
  python3 -c 'import sys,json; print(json.loads(sys.stdin.readline())["trace_id"])')
titulo "Trace no Jaeger"; echo "  http://localhost:16686/trace/$TRACE"
