# ADR-0007: Lançamento de compra via evento assíncrono (RabbitMQ + Transactional Outbox)

## Status
Aceito (2026-11-24) — proposto em 2026-11-19; aceito depois do teste de falha: com o inventory-service parado, `POST /purchases` respondeu `201`, o evento ficou esperando na fila (1 mensagem, 0 consumidores) e, ao religar o inventory, o lote foi criado sozinho, sem duplicar. O `CreateLot` síncrono foi removido do purchasing na mesma data.

## Contexto
Hoje o `CreatePurchase` do purchasing-service grava a compra no banco dele e **depois** chama `inventory.CreateLot` por gRPC, item a item. São dois bancos (ADR-0002), então não há transação entre eles:

- se o inventory estiver fora do ar ou cair no meio, a compra fica gravada com lotes faltando — e não existe rollback possível;
- o purchasing fica **acoplado no tempo** ao inventory: sem inventory no ar, não se lança compra.

Trocar a chamada por "gravar a compra e publicar no RabbitMQ" sozinho não resolve: é o **dual-write** — o processo pode cair entre o commit no banco e o publish (compra sem evento) ou publicar e falhar no commit (evento de compra que não existe).

## Decisão

### 1. Transactional Outbox no purchasing-service
- A compra, os itens **e o evento** são gravados na **mesma transação** do Postgres do purchasing (tabela `outbox`, migration `000003`). Ou existem os três, ou nenhum.
- Os ids da compra e dos itens são gerados no Go (`uuid.NewString()`), não pelo `DEFAULT` do banco, para o evento ser montado antes do `INSERT`.
- `outbox`: `id` (= `event_id`), `event_type`, `payload BYTEA` (bytes do protobuf), `created_at`, `published_at` (NULL = pendente). Índice parcial `WHERE published_at IS NULL`.

### 2. Relay com publisher confirms
- Goroutine no próprio purchasing-service que, em loop (intervalo curto, poucos segundos), busca eventos pendentes em ordem de `created_at` (com limite por rodada), publica cada um e **só marca `published_at` depois do confirm do broker**.
- Mensagem publicada como **persistente** (`delivery_mode = 2`), `content_type = application/x-protobuf`, `message_id = event_id`, `type = event_type`.
- Se o RabbitMQ estiver fora, os eventos se acumulam na outbox e saem quando ele voltar — o lançamento de compra **não depende** do broker estar no ar.
- Biblioteca: `github.com/rabbitmq/amqp091-go` (cliente oficial mantido pela equipe do RabbitMQ; licença BSD-2-Clause — confirmar ao adicionar).

### 3. Contrato do evento
- Protobuf `purchasing.v1.PurchaseCreated` em `purchasing-service/proto/purchasing/v1/events.proto` (dono: purchasing, que publica); cópia em `inventory-service/proto/purchasing/v1/` trocando só o `go_package`.
- **Um evento por compra**, não por item: o inventory cria todos os lotes da compra numa transação só.
- Campos: `event_id`, `occurred_at` (`google.protobuf.Timestamp`, instante), `purchase_id`, `received_at` (string `AAAA-MM-DD`, data de calendário sem fuso), `items[]` com `purchase_item_id`, `product_id`, `harvest`, `quantity_kg` (string decimal, **já em kg** — ADR-0004).
- Evolução: só acrescentar campo com número novo; nunca reutilizar número nem mudar tipo. Mudança incompatível = evento novo (`PurchaseCreatedV2`/routing key nova), não alteração do existente.

### 4. Topologia no RabbitMQ
- Exchange **`purchasing.events`**, tipo **topic**, durável. Routing key = `event_type` (`purchase.created`).
- Fila **`inventory.purchase-created`**, durável, ligada à exchange com a chave `purchase.created`. Cada consumidor futuro (ex.: financeiro) ganha **sua própria fila** ligada à mesma exchange — o purchasing não muda.
- Topic em vez de direct: permite bindings por padrão (`purchase.*`) quando surgirem mais eventos do contexto de compras; fanout descartado por não filtrar.
- Exchange e fila são declaradas pelo código na subida (declaração idempotente): o publisher declara a exchange; o consumidor declara exchange, fila e binding.

### 5. Consumidor idempotente no inventory-service
- Entrega é **at-least-once**: o relay pode publicar o mesmo evento duas vezes (caiu entre o confirm e o `UPDATE published_at`) e o broker pode reentregar (consumidor caiu antes do ack).
- **Chave de idempotência = `lots.purchase_item_id`, que passa a ser `UNIQUE`** (migration nova no inventory). É a chave de negócio natural: um item de compra gera exatamente um lote (ADR-0006). Numa **mesma transação**, o consumidor cria os lotes e as movimentações de entrada só dos itens que ainda não têm lote; se todos já existem, só dá ack.
  - Por que não só `event_id` (tabela `processed_events`): achado do QA em 2026-11-19 — durante a transição, o `CreateLot` síncrono e o evento criariam o lote do mesmo item duas vezes, e os lotes síncronos não têm `event_id`. A constraint no banco protege nesse caso e contra qualquer bug futuro, não só contra reentrega. Conferido antes: produção tinha 8 lotes para 8 `purchase_item_id` distintos (sem duplicata que impedisse a constraint).
- Ack manual, **só depois do commit**. Prefetch baixo.
- Mensagem que nunca vai dar certo (payload inválido) não pode voltar pra fila em loop: `nack` sem requeue → dead-letter queue `inventory.purchase-created.dlq`, via exchange direct `inventory.dlx` (`x-dead-letter-exchange`/`x-dead-letter-routing-key` na fila principal). Erro transitório (banco fora) → espera `RetryDelay` (2s) e `nack` com requeue, para não virar laço quente.
- A fila principal é **quorum queue** com `x-delivery-limit` 150 (≈ 5 min com retry de 2s): um erro classificado como transitório que nunca se resolve acaba na DLQ em vez de girar para sempre. Mensagem na DLQ é recuperável (reprocessar movendo de volta pela management UI), então o limite não perde dado. Pânico no handler é tratado como erro permanente (DLQ), para não virar CrashLoop.
- Quantidade em kg precisa caber em `NUMERIC(12,4)` (até 99.999.999,9999 e 4 casas): o inventory recusa fora disso (evento → DLQ; `CreateLot` → `InvalidArgument`) em vez de deixar o Postgres dar overflow ou arredondar para 0. O purchasing **arredonda o kg convertido para 4 casas** (quantidade × fator pode ter 8) e recusa a compra acima do limite, antes de gravar — então um evento válido nunca é recusado por isso.
- O `CreateLot` síncrono também ficou idempotente pela mesma constraint (devolve o lote existente), então a ordem entre ele e o evento durante a transição não importa.

### 6. Resposta da API
- `POST /purchases` passa a responder `201` **sem `lotId`** nos itens: o lote é criado alguns instantes depois (consistência eventual). A compra é um fato consumado (ADR-0008) no momento do `201`; o lote é consequência dela.
- A chamada síncrona `CreateLot` é removida do `CreatePurchase` só depois que o consumidor estiver em produção.

## Consequências
- Lançar compra deixa de depender de inventory e RabbitMQ estarem no ar; nenhum evento se perde.
- **Consistência eventual:** logo após o `201`, a consulta de estoque pode ainda não mostrar o lote. O frontend não pode assumir o `lotId` na resposta.
- O consumidor **tem** que ser idempotente — duplicata é comportamento esperado, não bug.
- Mais peças para operar: relay, topologia no broker, DLQ para monitorar, tabela `outbox` que cresce (limpeza de eventos publicados antigos fica como melhoria futura).
- Com mais de uma réplica do purchasing, dois relays podem publicar o mesmo evento — aceitável por causa da idempotência; se virar problema, `SELECT ... FOR UPDATE SKIP LOCKED`.
- Pendentes de observabilidade (Fase 6): propagar trace context nos headers da mensagem e métricas de mensagens processadas/falhas no inventory.

## Alternativas consideradas
- **Publicar direto no RabbitMQ dentro do `CreatePurchase`** — dual-write, descartado (ver Contexto).
- **Manter gRPC síncrono com retry** — continua com acoplamento temporal e não resolve queda no meio do loop.
- **Saga orquestrada / 2PC** — complexidade desproporcional: o fluxo é de mão única (compra → lote), sem compensação de negócio necessária.
- **JSON como formato** — descartado em favor de protobuf, que já é o contrato entre os serviços e tem regra clara de evolução por número de campo.
