#!/usr/bin/env sh
# Itens 9.1–9.4: usuário (401 x 403) e serviço-a-serviço (token Ed25519 com escopo).
# Usa grpcurl em container, na rede do compose, fazendo papel de intruso.
set -eu
. deploy/local/demo/lib.sh
NET=$(docker network ls --format '{{.Name}}' | grep mtv-erp-golang | head -1)
G="docker run --rm -i --network $NET fullstorydev/grpcurl:v1.9.3 -plaintext"
GA="docker run --rm -i --network $NET -v $PWD/auth-service/proto:/protos:ro fullstorydev/grpcurl:v1.9.3 -plaintext -import-path /protos -proto auth/v1/auth.proto"
codigo() { grep -E "Code|Message" || echo "  OK"; }

titulo "Usuário: 401 x 403 (gateway)"
OP=$(login operador@mtv.com.br)
echo "  sem token, lista produtos:     $(curl -s -o /dev/null -w '%{http_code}' "$API/products")"
echo "  operador, lista produtos:      $(curl -s -o /dev/null -w '%{http_code}' "$API/products" -H "Authorization: Bearer $OP")"
echo "  operador, CADASTRA produto:    $(curl -s -o /dev/null -w '%{http_code}' -X POST "$API/products" -H "Authorization: Bearer $OP" -H 'Content-Type: application/json' -d '{"name":"x"}')"

titulo "Serviço: chamando o catalog direto, sem token"
$G catalog-service:9090 catalog.v1.CatalogService/ListProducts 2>&1 | codigo

titulo "Serviço: pedindo token com segredo errado"
echo '{"client_id":"purchasing-service","client_secret":"chute"}' | $GA -d @ auth-service:9090 auth.v1.AuthService/IssueServiceToken 2>&1 | codigo

titulo "Serviço: token verdadeiro do purchasing (escopo catalog:read)"
SECRET=$(grep '^PURCHASING_CLIENT_SECRET=' .env | cut -d= -f2)
PT=$(printf '{"client_id":"purchasing-service","client_secret":"%s"}' "$SECRET" | $GA -d @ auth-service:9090 auth.v1.AuthService/IssueServiceToken |
  python3 -c 'import sys,json; print(json.load(sys.stdin)["accessToken"])')
unset SECRET
echo "$PT" | cut -d. -f2 | python3 -c 'import sys,base64,json; s=sys.stdin.read().strip(); s+="="*(-len(s)%4); d=json.loads(base64.urlsafe_b64decode(s)); print("  sub:", d["sub"], "| scope:", d["scope"], "| validade:", d["exp"]-d["iat"], "s")'
echo "  lendo unidades:"; $G -H "authorization: Bearer $PT" catalog-service:9090 catalog.v1.CatalogService/ListUnitsOfMeasure 2>&1 | grep -q '"id"' && echo "  OK"
echo "  CADASTRANDO produto:"; echo '{"name":"x"}' | $G -H "authorization: Bearer $PT" -d @ catalog-service:9090 catalog.v1.CatalogService/CreateProduct 2>&1 | codigo

titulo "Serviço: token adulterado (acrescentei catalog:write no payload)"
FORJADO=$(echo "$PT" | python3 -c 'import sys,base64,json; h,p,s=sys.stdin.read().strip().split("."); p+="="*(-len(p)%4); d=json.loads(base64.urlsafe_b64decode(p)); d["scope"]+=" catalog:write"; print(h+"."+base64.urlsafe_b64encode(json.dumps(d).encode()).decode().rstrip("=")+"."+s)')
echo '{"name":"x"}' | $G -H "authorization: Bearer $FORJADO" -d @ catalog-service:9090 catalog.v1.CatalogService/CreateProduct 2>&1 | codigo
