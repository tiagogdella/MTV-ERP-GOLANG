# Roteiro do vídeo — itens 7 a 10

**Duração alvo: ~10 min.** Tudo roda local (`docker compose`). Cada cena tem um script em `deploy/local/demo/` — nada de digitar comando longo ao vivo.
Detalhe de cada item (onde está no código, testes): `docs/apresentacao-2.md`. Diagramas: `docs/diagramas.md`.

## Preparação (fora da gravação)

1. `docker compose up -d --build --wait` na raiz (se o `.env` não existir: `./deploy/local/gen-env.sh` antes).
2. Deixar abertos: **VS Code** (código + preview do `docs/diagramas.md`), **terminal** na raiz, navegador com 3 abas: `localhost:3000` (logado como admin), `localhost:15672` (RabbitMQ → aba *Queues*; senha = `RABBITMQ_PASSWORD` do `.env`), `localhost:16686` (Jaeger).
3. Rodar `./deploy/local/demo/correlacao.sh` uma vez antes (esquenta o Jaeger e confirma que está tudo de pé).
4. Fonte do terminal grande. Esperar **1 min** sem logar antes da cena final (rate limit).

---

## 0. Abertura — 40s

**Tela:** diagrama 1 (`docs/diagramas.md`).
> "Esse é o ERP da MTV: front, um gateway REST, e quatro serviços em Go conversando por gRPC, cada um com seu banco. O lançamento de compra gera um evento no RabbitMQ que cria o lote no estoque. Vou mostrar os itens 7 a 10 rodando aqui no docker compose."

## 1. Item 10 — Containerização — 1 min

**Tela:** `compose.yaml` → `auth-service/Dockerfile` → `.env.example`.
> - **10.1:** "Dockerfile multi-stage: compila com a imagem do Go e a final é distroless, só o binário — sem compilador, sem shell."
> - **10.2:** "No compose, banco e RabbitMQ têm healthcheck e os serviços esperam com `service_healthy`; as migrations rodam antes com `service_completed_successfully`." *(mostrar o `pg_isready -h 127.0.0.1`: "por TCP, porque na primeira subida o Postgres sobe um servidor temporário e o check dava pronto cedo demais — achei isso testando com volume zerado")*
> - **10.3:** "Nenhuma senha no compose: tudo vem do `.env`, que está no gitignore; o `.env.example` documenta o que preencher e o `gen-env.sh` gera tudo aleatório."
> - **10.4:** *(gancho pra próxima cena)* "E se uma dependência cai? Vou derrubar o serviço de estoque agora."

## 2. Fluxo assíncrono com o serviço fora — 1min30 *(é o clímax, use a tela)*

**Script de apoio:** `./deploy/local/demo/falha-inventory.sh` (ou pela tela, abaixo).
1. Terminal: `docker compose stop inventory-service`
2. Front: lançar uma compra → toast "Os lotes aparecem no estoque em instantes".
3. RabbitMQ (aba Queues, esperar ~3s): `inventory.purchase-created` com **1 mensagem, 0 consumidores**.
4. Terminal: `docker compose start inventory-service` → front: tela de estoque mostra o lote novo.
> "A compra respondeu 201 mesmo com o estoque fora. O evento foi gravado junto com a compra, na mesma transação — o padrão outbox — e ficou esperando na fila. Quando o serviço voltou, consumiu e criou o lote sozinho. Se chegar duplicado, a constraint única no banco impede lote em dobro." *(se der tempo: diagrama 2 e 6)*

## 3. Item 8 — Observabilidade — 2 min

**Script:** `./deploy/local/demo/correlacao.sh`
> - **8.2:** "Mandei a compra com um `X-Request-Id`. O gateway devolve esse ID e repassa no metadata do gRPC — ele aparece no log de **todos** os serviços, inclusive no estoque, que recebeu pelo header da mensagem do RabbitMQ. A coluna da esquerda é quem chamou."
> - **8.1:** "Log estruturado em JSON com `slog`, nível ERROR para erro de infraestrutura."
> - **8.4:** *(abrir o link do Jaeger que o script imprime)* "Um trace só, do gateway até o consumidor da fila: o `traceparent` atravessa HTTP, gRPC e até a mensagem — a outbox guarda ele junto com o evento, senão o trace morreria no commit."
> - **8.3:** terminal `curl -s localhost:8080/metrics | grep http_requests_total | head` — "contagem e latência por rota, e a rota é o **molde** `/products/{id}`, nunca o ID real — senão cada produto viraria uma série nova."

## 4. Item 7 — Resiliência — 2 min

**Tela:** `api-gateway/internal/clients/viacep/viacep.go` (`http.Client{Timeout}` + `context.WithTimeout`) → `resilient.go`.
> **7.1:** "Toda chamada externa tem timeout no context e no próprio http.Client."

**Script:** `./deploy/local/demo/circuit-breaker.sh` (aponta o gateway para um ViaCEP inexistente)
> - **7.3:** "As três primeiras consultas falham, mas olha o log: cada uma tentou 3 vezes, com backoff exponencial e jitter. Só tenta de novo em erro passageiro — CEP inválido, um 400, não repete."
> - **7.2:** "Depois de 3 falhas seguidas o circuito abriu: a 4ª respondeu em 1 milissegundo, sem nem chamar o ViaCEP, com o fallback — endereço do cache se já foi consultado, senão um 503 pedindo pra preencher na mão. Depois de 30s ele fica meio-aberto e testa uma chamada antes de fechar." *(diagrama 7; o cache é provado no teste `TestResilient_FallbackServesCachedAddressWhenOpen`)*
> - Também no assíncrono: "o relay e o consumidor reconectam com pausa, e mensagem que falha 150 vezes vai pra dead-letter queue em vez de girar pra sempre."

## 5. Item 9 — Autenticação e autorização — 2 min

**Script:** `./deploy/local/demo/tokens.sh`
> - **9.2:** "Sem token: 401. Operador logado lista produtos: 200. Operador tentando cadastrar: 403 — autenticado, mas sem permissão."
> - **9.1:** "Entre serviços não existe chave compartilhada: cada serviço tem seu client_id e segredo e troca no auth por um token de 5 minutos. Chamando o catálogo sem token: Unauthenticated. Segredo errado: Unauthenticated."
> - **9.4:** "O token do purchasing só tem `catalog:read` — lê unidades, mas cadastrar produto dá PermissionDenied. Menor privilégio."
> - **9.3:** "Tentei adulterar: acrescentei `catalog:write` no token. Assinatura inválida — é Ed25519: só o auth tem a chave privada, os outros verificam com a pública, localmente. E o algoritmo é imposto por quem verifica: `alg: none` é recusado." *(mostrar `servicetoken/verify.go` → `WithValidMethods`)*
> - **9.5:** "As chaves e segredos vêm do `.env`, como mostrei no início."

## 6. Fechamento + item 7.4 — 1 min

**Script (por último!):** `./deploy/local/demo/rate-limit.sh`
> - **7.4:** "Login é alvo de força bruta: 5 tentativas por minuto por IP, depois 429 com Retry-After. E a chave é o IP da conexão, não o `X-Forwarded-For` — esse o atacante consegue forjar."
> - "Limitações que eu sei: a rede interna ainda não tem TLS — o próximo passo seria mTLS — e o HTTPS fica no Ingress do cluster. Os testes cobrem cada cenário que mostrei. Obrigado."

---

### Se algo falhar na gravação

- Serviço não sobe: `docker compose ps -a` e `docker compose logs <serviço>`.
- Esqueceu do rate limit e não consegue logar: espere 1 minuto.
- Circuit breaker ficou apontando pro ViaCEP falso: `docker compose up -d api-gateway`.
- Contador da fila no RabbitMQ zerado logo após parar o inventory: espere ~3s, ele atualiza com atraso.
