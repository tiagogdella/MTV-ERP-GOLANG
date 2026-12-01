# Funções comuns dos scripts de demo. Rodar os scripts na RAIZ do repositório,
# com o compose no ar. Precisa de curl, python3 e docker.
API=http://localhost:8080/api/v1

titulo() { printf '\n\033[1;36m== %s\033[0m\n' "$*"; }

login() { # login <email> → imprime o JWT
  curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' \
    -d "{\"email\":\"$1\",\"password\":\"admin123\"}" |
    python3 -c 'import sys,json; print(json.load(sys.stdin)["token"])'
}

primeiro_id() { # primeiro_id <rota> <token> [filtro no nome]
  curl -s "$API/$1" -H "Authorization: Bearer $2" | python3 -c '
import sys,json
d=json.load(sys.stdin); d=next(iter(d.values())) if isinstance(d,dict) else d
f=sys.argv[1] if len(sys.argv)>1 else ""
print([x for x in d if f in x["name"]][0]["id"])' "${3:-}"
}

compra() { # compra <token> <numero_nf> [request_id] → imprime o status HTTP
  sup=$(primeiro_id suppliers "$1"); prod=$(primeiro_id products "$1"); unit=$(primeiro_id units "$1" 50)
  curl -s -o /dev/null -w '%{http_code}' -X POST "$API/purchases" \
    -H "Authorization: Bearer $1" -H "X-Request-Id: ${3:-}" -H 'Content-Type: application/json' \
    -d "{\"supplierId\":\"$sup\",\"invoiceNumber\":\"$2\",\"invoiceDate\":\"$(date +%F)\",\"invoiceValue\":\"1000.00\",\"items\":[{\"productId\":\"$prod\",\"unitId\":\"$unit\",\"harvest\":\"11/2026\",\"quantity\":\"10\"}]}"
}

estoque() { # estoque <token> → total em kg do 1º produto
  prod=$(primeiro_id products "$1")
  curl -s "$API/products/$prod/stock" -H "Authorization: Bearer $1" |
    python3 -c 'import sys,json; d=json.load(sys.stdin); print(d["totalKg"], "kg em", len(d["lots"]), "lote(s)")'
}

nf() { date +%H%M%S; } # número de nota que não repete entre execuções
