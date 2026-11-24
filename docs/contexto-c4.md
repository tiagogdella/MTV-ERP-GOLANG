# Diagrama de contexto — ERP MTV

> Bounded contexts do MVP e como se relacionam. Baseado em `docs/requisitos.md` e no TODO (Fase 1 — "Definir os bounded contexts do MVP").

```mermaid
flowchart TB
    U[Usuário operador ou admin]

    subgraph SistemaERP[Sistema ERP MTV - escopo MVP]
        GW[api-gateway - BFF REST]
        AUTH[auth-service]
        CAT[catalog-service]
        PUR[purchasing-service]
        INV[inventory-service]
        MQ[[RabbitMQ - mensageria]]
    end

    subgraph PosMVP[Pós-MVP - backlog]
        SALES[sales-service]
        FIN[financial-service]
        FISCAL[fiscal-service]
        PART[partners-service]
        NOTIF[notification-service]
    end

    U -- REST/HTTP --> GW
    GW -- gRPC, valida token --> AUTH
    GW -- gRPC --> CAT
    GW -- gRPC --> PUR
    GW -- gRPC --> INV
    PUR -- gRPC, valida e converte kg --> CAT
    PUR -. evento CompraLançada .-> MQ
    MQ -. consome evento .-> INV
```

> Visão mais detalhada (bancos, ViaCEP, Jaeger, fluxo da compra, RabbitMQ, segurança entre serviços): `docs/diagramas.md`.

### Notas

- **gateway (BFF)** é o único ponto de entrada REST — nunca tem lógica de negócio própria, só traduz REST → gRPC e valida token com o `auth-service` antes de repassar (ver Fase 5 do TODO).
- **auth-service, catalog-service, purchasing-service, inventory-service**: cada um com seu próprio banco (database-per-service, RNF3) — não desenhei os bancos individualmente pra não poluir, mas vale lembrar que não existe FK física entre eles.
- **Fornecedor e cliente** vivem dentro de `catalog-service` (suposição registrada em `docs/requisitos.md`, ainda não confirmada de vez — revisitar se um dia `partners-service` sair do backlog).
- A seta `purchasing-service → RabbitMQ → inventory-service` **é o estado atual** desde 2026-11-24 (ADR-0007, aceita): a compra grava o evento `PurchaseCreated` na outbox e o lote é criado pelo consumidor do inventory. A chamada gRPC síncrona `CreateLot` que existia na Fase 4 foi removida. *(Histórico: era NATS até 2026-08-27 — ADR-0009.)*
- `purchasing-service → catalog-service` é a única chamada gRPC entre serviços de domínio: valida fornecedor/produto e converte a quantidade para kg antes de gravar a compra.
- Toda chamada gRPC entre serviços leva um **token de serviço** (JWT Ed25519 com escopo, emitido pelo auth) — ver `docs/apresentacao-2.md` item 9.1.
- **Pós-MVP** (sales, financial, fiscal, partners, notification) documentado como caixa separada, sem seta ainda — são bounded contexts que existem no raciocínio de negócio (`docs/requisitos.md` já tem RF-VEN/RF-FIN pra eles) mas não têm integração desenhada até esse ponto do projeto.
