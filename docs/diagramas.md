# Diagramas da arquitetura — ERP MTV

> Desenhados a partir do código em 2026-11-24 (estado atual, não o planejado). Mermaid: renderiza no GitHub e no VS Code (preview do Markdown).
> Ordem sugerida na apresentação: **1** (visão geral) → **2 → 3 → 4** (a história do RabbitMQ) → **5** (junto da demo ao vivo) → **6** → **7, 8, 9** (critérios do professor).

---

## 0. System design em um fluxograma

Visão única do caminho de uma requisição: borda → serviços gRPC → outbox/RabbitMQ → estoque, com os bancos isolados e a observabilidade. Versão visual (com o passo a passo da compra e as garantias por item do professor): artifact "System design ERP MTV".

```mermaid
flowchart LR
    U(["Funcionário"]) --> FE["frontend<br/>Nuxt SPA · nginx"]

    subgraph BORDA["api-gateway · a única porta de entrada"]
        direction TB
        G1["X-Request-Id · log JSON<br/>span OpenTelemetry"] --> G2["rate limit no login<br/>5 por minuto por IP → 429"]
        G2 --> G3["JWT do usuário<br/>401 sem token · 403 sem papel"]
        G3 --> G4["REST → gRPC<br/>+ token de serviço"]
    end
    FE -- "HTTP / JSON" --> G1

    subgraph SYNC["serviços de domínio · gRPC síncrono"]
        direction TB
        AUTH["auth-service<br/>login · emite token<br/>de serviço Ed25519"]
        CAT["catalog-service<br/>produtos · unidades<br/>fornecedores · kg"]
        PUR["purchasing-service<br/>lança a compra"]
        INV["inventory-service<br/>lotes · movimentações"]
    end
    G4 -- "gRPC" --> AUTH
    G4 -- "gRPC" --> CAT
    G4 -- "gRPC" --> PUR
    G4 -- "gRPC" --> INV
    PUR -- "gRPC · escopo catalog:read" --> CAT
    G4 -. "HTTP · timeout, retry, circuit breaker" .-> VIA(["ViaCEP<br/>API externa"])

    subgraph ASYNC["assíncrono · RabbitMQ"]
        direction TB
        OB[("outbox<br/>mesma transação<br/>da compra")] --> RL["relay a cada 2s<br/>confirm + mandatory"]
        RL --> EX{{"exchange<br/>purchasing.events<br/>topic"}}
        EX --> Q[("fila quorum<br/>inventory.purchase-created")]
        Q -. "inválida ou 150 falhas" .-> DLQ[("dead-letter<br/>queue")]
    end
    PUR -- "INSERT compra + itens + evento" --> OB
    Q -- "consome · ack após commit<br/>idempotente por item" --> INV

    AUTH --- ADB[("auth-db")]
    CAT --- CDB[("catalog-db")]
    PUR --- PDB[("purchasing-db")]
    INV --- IDB[("inventory-db")]

    SYNC -. "traces OTLP · /metrics" .-> OBS(["Jaeger · Prometheus"])
```

---

## 1. Arquitetura do sistema

Cada serviço tem o **seu** banco (ADR-0002) e ninguém lê o banco do outro. Linha cheia = chamada **síncrona** (gRPC, quem chama espera a resposta). Linha tracejada = **evento** assíncrono (quem publica não espera).

```mermaid
flowchart LR
    U(["Usuário<br/>navegador"])
    FE["frontend<br/>Nuxt (SPA)"]
    GW["api-gateway<br/>REST → gRPC"]

    subgraph servicos["Serviços de domínio"]
        AUTH["auth-service"]
        CAT["catalog-service"]
        PUR["purchasing-service"]
        INV["inventory-service"]
    end

    MQ[["RabbitMQ"]]
    VIA(["ViaCEP<br/>API externa"])
    JAE(["Jaeger<br/>traces"])

    AUTHDB[("auth-db")]
    CATDB[("catalog-db")]
    PURDB[("purchasing-db")]
    INVDB[("inventory-db")]

    U --> FE -- "HTTP/JSON" --> GW
    GW -- "gRPC" --> AUTH
    GW -- "gRPC" --> CAT
    GW -- "gRPC" --> PUR
    GW -- "gRPC" --> INV
    GW -- "HTTP + retry + circuit breaker" --> VIA
    PUR -- "gRPC (valida fornecedor/produto, converte kg)" --> CAT
    PUR -. "evento PurchaseCreated" .-> MQ
    MQ -. "consome" .-> INV

    AUTH --- AUTHDB
    CAT --- CATDB
    PUR --- PURDB
    INV --- INVDB

    servicos -. "spans OTLP" .-> JAE
```

- O **gateway** é a única porta de entrada: valida o login do usuário (no auth) e traduz REST → gRPC. Não tem regra de negócio.
- O **purchasing não fala mais com o inventory** por gRPC: o lote nasce do evento (ADR-0007).
- Toda chamada gRPC entre serviços leva um **token de serviço** (diagrama 8) e o **traceparent / request ID** (diagrama 9).

---

## 2. O problema: dual-write (por que existe a outbox)

Gravar no banco **e** publicar no RabbitMQ são duas escritas em dois sistemas — não existe transação que cubra os dois.

```mermaid
flowchart TB
    subgraph antes["❌ Jeito ingênuo: grava e publica"]
        direction TB
        A1["BEGIN<br/>INSERT compra + itens<br/>COMMIT"] --> A2{{"💥 processo cai aqui"}}
        A2 --> A3["publish no RabbitMQ<br/>nunca acontece"]
        A3 --> A4["Compra existe,<br/>lote NUNCA é criado"]
    end

    subgraph depois["✅ Transactional Outbox"]
        direction TB
        B1["BEGIN<br/>INSERT compra + itens<br/>INSERT outbox (evento)<br/>COMMIT"] --> B2["Ou grava os três,<br/>ou nenhum"]
        B2 --> B3["Relay lê a outbox<br/>e publica depois"]
        B3 --> B4["Caiu antes de publicar?<br/>Evento continua pendente<br/>e sai na próxima rodada"]
    end
```

- Analogia: em vez de correr até o correio no meio da reunião, a carta vai pra **caixa de saída** do escritório; o office-boy (relay) passa a cada 2s levando o que estiver lá.
- Preço: o relay pode entregar a mesma carta **duas vezes** (caiu entre publicar e marcar como enviada) → o consumidor precisa ser **idempotente** (diagrama 6).

---

## 3. Fluxo de uma compra: do clique ao lote

```mermaid
sequenceDiagram
    autonumber
    actor U as Usuário
    participant GW as api-gateway
    participant PUR as purchasing-service
    participant PDB as purchasing-db
    participant MQ as RabbitMQ
    participant INV as inventory-service
    participant IDB as inventory-db

    U->>GW: POST /purchases (nota + itens)
    GW->>PUR: gRPC CreatePurchase
    Note over PUR: valida no catalog (fornecedor, produto)<br/>e converte cada item para kg
    PUR->>PDB: BEGIN · compra + itens + outbox · COMMIT
    PUR-->>GW: compra criada
    GW-->>U: 201 Created (sem lotId — o lote vem a seguir)

    loop relay a cada 2s
        PUR->>PDB: SELECT eventos pendentes
        PUR->>MQ: publish purchase.created (persistente, mandatory)
        MQ-->>PUR: confirm (gravei e roteei para uma fila)
        PUR->>PDB: UPDATE outbox SET published_at
    end

    MQ->>INV: entrega a mensagem
    INV->>IDB: BEGIN · lotes + entradas de estoque · COMMIT
    INV-->>MQ: ack (só depois do commit)
    Note over U,IDB: Alguns instantes depois, o estoque mostra o lote (consistência eventual)
```

- **Por que `201` sem lote:** a compra é um fato consumado no momento do commit (ADR-0008); o lote é consequência dela e chega logo depois.
- **Ordem que importa:** o relay só marca "publicado" **depois** do confirm; o inventory só dá ack **depois** do commit. Na dúvida, repete — nunca perde.

---

## 4. Topologia no RabbitMQ

```mermaid
flowchart LR
    PUB["relay do<br/>purchasing"] -- "routing key<br/>purchase.created" --> EX{{"exchange<br/>purchasing.events<br/>(topic)"}}
    EX -- "binding<br/>purchase.created" --> Q[("fila quorum<br/>inventory.purchase-created<br/>limite: 150 entregas")]
    Q -- "prefetch 10<br/>ack manual" --> CON["consumidor<br/>inventory"]

    EX -. "nenhuma fila ligada?<br/>mandatory: mensagem volta" .-> PUB
    CON -. "payload inválido<br/>(nack sem requeue)" .-> DLX{{"exchange<br/>inventory.dlx<br/>(direct)"}}
    Q -. "falhou 150 vezes" .-> DLX
    DLX --> DLQ[("inventory.purchase-created.dlq<br/>aguarda um humano")]
    CON -. "erro passageiro (banco fora):<br/>espera 2s e devolve" .-> Q

    FUT["financeiro<br/>(futuro)"] -. "sua própria fila,<br/>binding purchase.*" .-> EX
```

- **Exchange não guarda nada**, só roteia. Quem guarda é a **fila**.
- **topic** em vez de fanout: um consumidor futuro liga a própria fila em `purchase.*` sem mexer no purchasing.
- **mandatory**: sem ele, uma exchange sem fila ligada descarta a mensagem **e mesmo assim confirma** — o relay acharia que entregou.
- **DLQ**: mensagem que nunca vai dar certo sai do caminho em vez de travar a fila em loop.

---

## 5. Cenário de falha: inventory fora do ar

É o roteiro da demo ao vivo.

```mermaid
sequenceDiagram
    autonumber
    actor U as Usuário
    participant GW as api-gateway
    participant PUR as purchasing
    participant MQ as RabbitMQ
    participant INV as inventory

    Note over INV: docker compose stop inventory-service
    U->>GW: POST /purchases
    GW->>PUR: CreatePurchase
    PUR-->>GW: ok
    GW-->>U: 201 Created ✅ (a compra não depende do inventory)
    PUR->>MQ: publish purchase.created
    MQ-->>PUR: confirm
    Note over MQ: fila: 1 mensagem, 0 consumidores<br/>(management UI, porta 15672)
    Note over INV: docker compose start inventory-service
    INV->>MQ: reconecta e consome
    MQ->>INV: mensagem que estava esperando
    INV->>INV: cria o lote
    INV-->>MQ: ack
    Note over U,INV: Estoque atualizado sozinho, sem ninguém reenviar nada
```

- Antes da Fase 6, o mesmo cenário dava **erro** na compra (o purchasing chamava o inventory direto e esperava).
- Dica de demo: o contador da fila leva ~3s pra atualizar depois de parar o inventory.

---

## 6. Duplicata e idempotência

Entrega **at-least-once**: o mesmo evento pode chegar duas vezes. O banco garante que o efeito acontece uma vez só.

```mermaid
sequenceDiagram
    autonumber
    participant MQ as RabbitMQ
    participant INV as inventory
    participant DB as inventory-db

    MQ->>INV: PurchaseCreated (item X, 300 kg)
    INV->>DB: INSERT lote ON CONFLICT (purchase_item_id) DO NOTHING
    DB-->>INV: 1 linha → lote criado
    INV->>DB: INSERT entrada de 300 kg
    Note over INV: 💥 cai antes do ack
    MQ->>INV: mesma mensagem de novo (redelivered)
    INV->>DB: INSERT lote ON CONFLICT (purchase_item_id) DO NOTHING
    DB-->>INV: 0 linhas → já existia
    Note over INV: não cria outra entrada<br/>(senão o saldo dobraria para 600 kg)
    INV-->>MQ: ack
```

- **Chave de idempotência = `purchase_item_id`** (UNIQUE no banco): um item de compra gera exatamente um lote (ADR-0006).
- Por que não um "SELECT antes do INSERT": dois consumidores leriam "não existe" ao mesmo tempo e os dois inseririam (race condition). O `ON CONFLICT` faz checar-e-inserir numa operação só.
- Resumo de entrevista: **at-least-once + idempotência = efeito exactly-once**.

---

## 7. Circuit breaker do ViaCEP (item 7.2)

```mermaid
stateDiagram-v2
    [*] --> Fechado
    Fechado --> Fechado: sucesso<br/>ou CEP inválido / inexistente (erro de negócio)
    Fechado --> Aberto: 3 consultas seguidas com falha de infra<br/>(cada uma já com até 3 tentativas + backoff)
    Aberto --> MeioAberto: depois de 30s
    MeioAberto --> Fechado: consulta de teste deu certo
    MeioAberto --> Aberto: consulta de teste falhou

    Fechado: Fechado — chama o ViaCEP normalmente
    Aberto: Aberto — NEM chama o ViaCEP<br/>fallback: endereço do cache (24h)<br/>ou 503 "preencha manualmente"
    MeioAberto: Meio-aberto — deixa passar 1 consulta de teste
```

- Igual ao disjuntor de casa: desarma pra proteger, e alguém testa antes de religar.
- O **retry** fica por dentro do breaker: só tenta de novo em erro passageiro (timeout, conexão recusada, 5xx), nunca em 400/404.

---

## 8. Token entre serviços (itens 9.1 e 9.4)

```mermaid
sequenceDiagram
    autonumber
    participant PUR as purchasing-service
    participant AUTH as auth-service
    participant CAT as catalog-service

    Note over AUTH: chave PRIVADA Ed25519 (só o auth)
    Note over CAT: chave PÚBLICA (só verifica, não assina)

    PUR->>AUTH: IssueServiceToken(client_id, client_secret)
    AUTH-->>PUR: JWT 5 min · sub=purchasing-service · scope=catalog:read
    Note over PUR: guarda em memória e renova 30s antes de vencer

    PUR->>CAT: GetProduct + authorization: Bearer token
    Note over CAT: verifica assinatura, algoritmo (só EdDSA),<br/>emissor e validade — sem chamar o auth
    CAT-->>PUR: ✅ produto (tem catalog:read)

    PUR->>CAT: CreateProduct + mesmo token
    CAT-->>PUR: ❌ PermissionDenied (403): falta catalog:write

    Note over CAT: sem token, token adulterado ou expirado<br/>→ Unauthenticated (401)
```

- **Identidade por chamador**: cada serviço tem o próprio segredo e o próprio token — não existe uma chave única compartilhada.
- **Menor privilégio**: o purchasing só lê o catálogo; ninguém tem `inventory:write` (lote só nasce pelo evento).
- O log de cada chamada mostra `caller` — dá pra saber quem chamou o quê.

---

## 9. A viagem do request ID e do trace (itens 8.2 e 8.4)

O mesmo identificador atravessa HTTP, gRPC, banco e fila — por isso um `grep` acha a requisição em todos os serviços, e o Jaeger mostra **um único trace** (13 spans) do gateway ao inventory.

```mermaid
flowchart LR
    C(["cliente"]) -- "header HTTP<br/>X-Request-Id" --> GW["api-gateway<br/>gera o ID se não vier<br/>e devolve na resposta"]
    GW -- "metadata gRPC<br/>x-request-id + traceparent" --> PUR["purchasing"]
    GW -- "metadata gRPC" --> AUTH["auth"]
    PUR -- "metadata gRPC" --> CAT["catalog"]
    PUR -- "colunas request_id<br/>e traceparent" --> OB[("outbox")]
    OB -- "relay lê" --> RL["relay"]
    RL -- "headers AMQP" --> MQ[["RabbitMQ"]]
    MQ -- "headers AMQP" --> INV["inventory<br/>continua o mesmo trace"]
```

- Sem a outbox guardar o `traceparent`, o trace "morreria" no commit: o relay roda depois, em outra goroutine, sem o contexto da requisição.
- Demo: `curl -H "X-Request-Id: demo-1" ...` e depois `docker compose logs | grep demo-1`; no Jaeger (porta 16686), abrir o trace da compra.
