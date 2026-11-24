# Apresentação 2 — itens do professor (7 a 10)

**Semana de 30/11/2026 · roda local com `docker compose`** (o cluster fica na rede da empresa).
Este arquivo é o **acompanhamento**: o que cada item pede, o estado, onde está no código e como mostrar ao vivo. Quando tudo estiver ✅, ele vira o roteiro da demo.

Legenda: ✅ pronto e testado · 🟡 parcial · ❌ falta · 🔜 em andamento

## Checklist no Mac (fazer ANTES do dia — e de novo no dia)

Na raiz do projeto, com o Docker Desktop aberto e internet (1º build baixa imagens):

1. Gerar os segredos (só na 1ª vez; cria o `.env`, que não vai pro git):
   ```bash
   ./deploy/local/gen-env.sh
   ```
2. **Teste de 1ª subida do zero** — prova que o compose sobe com volume novo (foi onde achamos a corrida do healthcheck do Postgres/RabbitMQ):
   ```bash
   docker compose down -v
   ```
   ```bash
   docker compose up -d --build --wait --wait-timeout 300
   ```
   Tem que voltar sem erro. Se algo falhar: `docker compose ps -a` e `docker compose logs <serviço>`.
3. Conferir: login em http://localhost:3000, lançar uma compra, ver o lote no estoque.
4. ⚠️ Se apagar/gerar o `.env` de novo, **sempre** `docker compose down -v` antes: o Postgres guarda a senha antiga no volume e as migrations falham com `password authentication failed`.

| O quê | Onde |
|---|---|
| Sistema | http://localhost:3000 (`admin@mtv.com.br` / `admin123`; `operador@mtv.com.br` / `admin123`) |
| Swagger | http://localhost:8080/swagger/index.html |
| RabbitMQ | http://localhost:15672 (usuário `mtv`, senha = `RABBITMQ_PASSWORD` do `.env`) |
| Jaeger | http://localhost:16686 |

---

## 7 — Resiliência em chamadas externas

| # | Pede | Estado | Onde / como mostrar |
|---|---|---|---|
| 7.1 | Toda chamada HTTP de saída com timeout explícito | ✅ | `api-gateway/internal/clients/viacep/viacep.go` — `context.WithTimeout` por chamada **e** `http.Client{Timeout}` como teto. Chamadas gRPC herdam o deadline do `middleware.Timeout(10s)` do gateway. |
| 7.2 | Circuit breaker com estados e fallback | ✅ | `api-gateway/internal/clients/viacep/resilient.go` (`sony/gobreaker`, MIT). **Fechado** → 3 consultas seguidas com falha de infra → **aberto** (30s sem nem chamar o ViaCEP) → **meio-aberto** (deixa 1 consulta de teste; deu certo → fecha). CEP inválido/inexistente **não** conta como falha. **Fallback:** endereço já consultado vem do cache (24h); CEP novo → `503` + `Retry-After: 30` + "preencha o endereço manualmente". Testes: `resilient_test.go` (abre, não chama mais, meio-aberto fecha, cache serve). |
| 7.3 | Retry com backoff só em erro transitório | ✅ | ViaCEP: até 3 tentativas, backoff exponencial **com jitter** (200ms, 400ms ± 50%), só em timeout/conexão recusada/5xx — **nunca** em 400/404 (teste `DoesNotRetryBusinessErrors`); para de esperar se o cliente desistiu (ctx). 2s por tentativa, cabe no timeout de 10s da requisição. RabbitMQ: relay e consumidor reconectam com pausa; consumidor espera 2s antes de devolver a mensagem e manda pra DLQ após 150 entregas. |
| 7.4 | Rate limit em endpoint sensível | ✅ | `api-gateway/internal/ratelimit/ratelimit.go` (`go-chi/httprate`, MIT): `POST /auth/login` aceita **5 tentativas por minuto por IP** → `429` + `Retry-After: 60`. Chave = IP da conexão, **não** o `X-Forwarded-For` (forjável — teste `ForgedForwardedForDoesNotBypass`). **Demo:** `for i in $(seq 7); do curl -s -o /dev/null -w "%{http_code}\n" -X POST localhost:8080/api/v1/auth/login -H 'Content-Type: application/json' -d '{"email":"admin@mtv.com.br","password":"errada"}'; done` → 5× `401`, depois `429`. ⚠️ Faça isso **por último** ou espere 1 min: o seu IP fica bloqueado para logar. |

## 8 — Observabilidade

| # | Pede | Estado | Onde / como mostrar |
|---|---|---|---|
| 8.1 | Log estruturado com nível e contexto | ✅ | `slog` JSON em todos os serviços. Gateway trocou o `middleware.Logger` (texto) por `internal/logging/http.go` (rota-molde, status, duração, `request_id`, `trace_id`). Erros de infra saem como `ERROR`. |
| 8.2 | Correlation ID gerado na borda e propagado | ✅ | Gateway gera/aceita `X-Request-Id` e devolve no header da resposta → metadata gRPC `x-request-id` → `interceptors/requestid.go` em cada serviço → **outbox** (coluna `request_id`) → header AMQP → consumidor do inventory. **Demo:** `curl -H "X-Request-Id: demo-1" ...` e `docker compose logs \| grep demo-1` mostra o ID no gateway, auth, purchasing, catalog e inventory. |
| 8.3 | Métricas sem explodir cardinalidade | ✅ | Gateway: `http_requests_total{method,route,status}` + histograma, com `route` = **molde** do chi (`/products/{id}`), nunca a URL real. Serviços: `grpc_server_handled_total{grpc_method,grpc_code}`. Inventory: `inventory_messages_processed_total{queue,result}`. Mostrar `curl localhost:8080/metrics`. |
| 8.4 | Tracing atravessa as chamadas (não só dentro de cada serviço) | ✅ | Antes: cada serviço tinha tracer, mas nenhuma chamada de saída levava o `traceparent` (o gateway nem aparecia no Jaeger). Agora: `otelhttp` na borda + `otelgrpc.NewClientHandler()` em todo client gRPC + `traceparent` gravado na outbox e levado no header AMQP. **Demo:** Jaeger → 1 trace com 13 spans: gateway → auth → purchasing → catalog (3×) → `publish purchase.created` → `consume inventory.purchase-created`. |

## 9 — Autenticação e autorização entre serviços

| # | Pede | Estado | Onde / como mostrar |
|---|---|---|---|
| 9.1 | Identidade por chamador + token (não chave estática) | ✅ | **Client credentials.** Cada serviço que chama outro (gateway, purchasing) tem `client_id` + `client_secret` próprios e troca no auth (`IssueServiceToken`) por um JWT de **5 min** assinado com **Ed25519** (`sub` = serviço, `scope`, `jti`). Quem recebe (auth, catalog, inventory, purchasing) verifica com a **chave pública**, localmente — sem chamar o auth a cada requisição. `internal/servicetoken/` em cada serviço: `issuer.go` (só auth), `verify.go` (interceptor), `source.go` (cache + renova 30s antes de vencer; vai em toda chamada via `grpc.WithPerRPCCredentials`). Log de cada chamada mostra `caller` (quem chamou). **Demo (grpcurl na rede do compose):** sem token → `Unauthenticated`; segredo errado → `Unauthenticated`; token adulterado → assinatura inválida. Limitação conhecida: rede interna sem TLS (próximo passo: mTLS). |
| 9.2 | 401 ≠ 403 | ✅ | `api-gateway/internal/auth/middleware.go`: `RequireAuth` → 401 (sem token/inválido/expirado), `RequireRole` → 403. Entre serviços: `Unauthenticated` vs `PermissionDenied`. |
| 9.3 | Biblioteca madura + algoritmo imposto por quem verifica | ✅ | `golang-jwt/jwt/v5`; `ValidateToken` com `WithValidMethods(HS256)` + `WithExpirationRequired`. Teste `TestValidateToken_RejectsOtherAlgorithms` prova que `alg:none` e HS512 são recusados. Token de serviço: só `EdDSA`. |
| 9.4 | Token carrega permissão/escopo | ✅ | **Serviços:** política em `auth-service/internal/servicetoken/issuer.go` (`ClientScopes`, menor privilégio): gateway tem `catalog:read/write`, `inventory:read`, `purchasing:write`, `auth:*`; purchasing só `catalog:read`. Cada serviço mapeia método → escopo; método fora do mapa é negado. Demo: token do purchasing chamando `CreateProduct` → `PermissionDenied: serviço "purchasing-service" não tem o escopo "catalog:write"`; o mesmo token lendo unidades → OK. Ninguém tem `inventory:write` (lote só nasce pelo evento). **Usuários:** claim `role`; cadastros (POST/PATCH de produto, fornecedor, unidade, usuário) só `admin`. Demo: `operador@mtv.com.br` cria produto → `403`, lista produtos → `200`, lança compra → `201`. |
| 9.5 | Segredos via env, `.env.example` | ✅ | Serviços leem tudo de env e validam na subida (`internal/config`, fail-fast). Compose: nenhum valor no `compose.yaml` — tudo `${VAR:?...}` vindo do `.env`; sem `.env` ele para dizendo qual variável falta. `.env.example` documenta cada variável; `deploy/local/gen-env.sh` gera tudo aleatório (`openssl rand`, arquivo com permissão 600). Produção: Secrets do k8s (`deploy/*/secret.yaml` são só moldes). |

## 10 — Containerização e orquestração

| # | Pede | Estado | Onde / como mostrar |
|---|---|---|---|
| 10.1 | Dockerfile multi-stage, imagem enxuta | ✅ | Serviços Go: `golang:1.25` → `distroless/static` (só o binário). Front: `node` → `nginx-unprivileged`. |
| 10.2 | Compose com healthcheck + `service_healthy` | ✅ | `compose.yaml`: Postgres (`pg_isready -h 127.0.0.1` — por TCP, porque na 1ª subida o initdb roda um servidor temporário só no socket e o check sem `-h` dava "pronto" cedo demais) e RabbitMQ (`check_port_connectivity` + `start_period: 60s`); serviços usam `service_healthy` e `service_completed_successfully` (migrations). 🔜 Falta o teste de 1ª subida do zero no Mac (checklist lá em cima). |
| 10.3 | Nenhum segredo commitado; `.env` fora do git | ✅ | `.env` no `.gitignore` (`git check-ignore .env` confirma); `.env.example` versionado só com nomes e explicações. Única credencial no repo: o hash bcrypt do usuário **de demo** (`deploy/local/seed-auth.sql`), que não existe em produção. |
| 10.4 | Não morre irrecuperável se subir antes da dependência | ✅ | RabbitMQ fora na subida: o serviço sobe com WARN e reconecta sozinho (visto no próprio compose). Banco fora: sai com erro claro e o compose reinicia (`restart: unless-stopped`). |

---

## Ordem do que falta

1. ✅ Suítes verdes depois do tracing/correlation ID (as falhas eram timeout por rodar 4 suítes com containers ao mesmo tempo; isoladas passam).
2. ✅ 7.2 + 7.3 (ViaCEP: retry com backoff + circuit breaker + fallback).
3. ✅ 7.4 (rate limit no login).
4. ✅ 9.5 / 10.3 (`.env` + `.env.example`). 🔜 Teste de 1ª subida do zero fica para o Mac (checklist no topo).
5. ✅ 9.1 + 9.4 (tokens de serviço Ed25519 com escopo; `RequireRole("admin")` nos cadastros).
6. Roteiro da demo, item por item, a partir desta tabela.
