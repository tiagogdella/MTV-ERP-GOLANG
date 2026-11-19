# MTV-ERP-GOLANG — instruções para agentes de código

> Fonte única de verdade para agentes neste repositório. Vale para OpenCode e para Claude Code (`CLAUDE.md` importa este arquivo).

## Visão geral

ERP de arroz (MTV). Monorepo **sem `go.work`**: cada serviço é um módulo Go independente (`go 1.25`), com gRPC + HTTP (saúde e métricas), banco próprio e contratos protobuf locais. Deploy é manual em k3s, com manifestos versionados em `deploy/`.

| Área | Conteúdo |
| --- | --- |
| `api-gateway/` | Entrada HTTP (chi), Swagger, proxy gRPC para os serviços |
| `auth-service/`, `catalog-service/`, `inventory-service/`, `purchasing-service/` | Serviços de domínio |
| `service-template/` | Molde para criar um serviço novo (código + `deploy/service-template/`) |
| `frontend/` | Nuxt 4 + Vue 3, PrimeVue 4.5.5, Tailwind 4, Pinia, Zod/VeeValidate; SPA (`ssr: false`) |
| `deploy/` | Manifests Kubernetes por componente, namespace `mtv-erp` |
| `docs/` | Requisitos, modelo de dados, fluxos, design, ADRs e guia de deploy |
| `TODO.md` | Documento vivo com fases e itens `- [ ]` / `- [x]` |
| `Roteiro ERP Arroz.md` | Roteiro geral do projeto |

Layout típico de um serviço: `cmd/server/main.go`, `internal/config`, `internal/db`, `internal/service`, `internal/grpcserver`, `internal/interceptors`, `internal/observability`, `internal/health`, `internal/pb` (gerado), `proto/`, `migrations/`.

## Regras invioláveis

1. **Nunca edite `internal/pb/**/*.pb.go` na mão.** São gerados por `buf` a partir de `proto/`.
2. **Respeite as decisões registradas** em `docs/adr/`. Em particular:
   - ADR-0001: microsserviços + gRPC.
   - ADR-0002: database-per-service — referências entre contextos são IDs lógicos, **nunca FK física** entre bancos.
   - ADR-0004: **kg é a unidade canônica de estoque**; conversão acontece na borda (entrada/saída).
   - ADR-0005: unidade de comercialização tem `fator_conversao_kg`; fator usado fica travado — corrija criando outra unidade, não alterando a existente.
   - ADR-0006: **não existe estoque sem lote**; toda movimentação referencia um lote.
   - ADR-0008: operações modelam **fato consumado**, não estado pendente.
   - ADR-0007 (proposto, em implementação): lançamento de compra via evento `PurchaseCreated` com **Transactional Outbox**, relay com publisher confirms e consumidor **idempotente** no inventory. Leia antes de mexer em compras, outbox ou mensageria.
   - ADR-0009: RabbitMQ para mensageria; ADR-0003 está supersedida.
3. Antes de alterar regra de negócio, leia `docs/requisitos.md`, `docs/modelo-dados.md` e a ADR aplicável. Se o requisito estiver em aberto no `TODO.md`, documente a suposição em vez de travar a implementação.
4. **Um serviço por vez.** Integração entre serviços é por gRPC ou evento, nunca por acesso ao banco do outro.
5. Não faça `commit`, `push`, `kubectl apply/delete` nem deploy sem pedir. Não reescreva histórico. Não desfaça nem sobrescreva trabalho não commitado que você não criou.
6. Nunca coloque segredos, kubeconfig, tokens ou DSN com senha real no repo. Os `deploy/*/secret.yaml` são moldes; a credencial verdadeira vive só no cluster (ver `docs/deploy.md`).
7. Idioma: documentação, comentários, mensagens de erro/log e commits em **português do Brasil**; identificadores de código em inglês. Commits seguem `tipo(escopo): descrição` (`feat`, `fix`, `docs`, `refactor`, `test`, `chore`, `deploy`).

## Cluster compartilhado (k3s em `192.168.1.44`)

O cluster roda **um sistema de produção real de outro projeto**. Detalhes e comandos em `docs/deploy.md`.

- **Nunca mexa no namespace `comprassularroz`** — nem leitura de Secrets, nem apply, nem delete. Isso inclui o `ghcr-secret` de lá. Nosso projeto vive só em `mtv-erp`.
- **Todo Ingress nosso tem `host:` próprio** (`*.192.168.1.44.nip.io`), nunca vazio nem `*` — o Ingress de produção não tem host e captura todo o tráfego da porta 80. Antes de aplicar Ingress novo: `--dry-run=server`, foto do sistema deles (`curl -s -o /dev/null -w "%{http_code} %{size_download}\n" http://192.168.1.44/`) antes e depois.
- **Nunca `kubectl apply -f deploy/<componente>/` na pasta inteira** — os `secret.yaml` são moldes com senha falsa e sobrescrevem o Secret real. Liste os arquivos explicitamente.
- **Nunca imprima credenciais** no terminal/log (`echo $DATABASE_URL`, `kubectl get secret -o yaml` sem filtro). Monte DSNs a partir do Secret sem exibir; senha lida com `base64 -d` vai pro clipboard, não pra tela.
- Não apague dados dos bancos de produção (`mtv-erp`) sem pedido explícito, mesmo dado de teste.
- Migration nova precisa ser aplicada no banco do cluster **antes** do deploy da imagem que depende dela.

## Dependências

- **Confira a licença antes de sugerir/adicionar qualquer pacote** (Go ou npm) e diga qual é. Prefira MIT/BSD/Apache-2.0.
- npm: instale com `--save-exact`. **PrimeVue fica travado em 4.5.5** (MIT) — a v5+ é comercial; não atualize.
- Go: prefira a stdlib e o que já está no `go.mod` do serviço; justifique dependência nova.

## Convenções de implementação

- **Go:** `gofmt`; entrypoint em `cmd/server`; regras de negócio em `internal/service`; persistência em `internal/db`; handlers gRPC em `internal/grpcserver`. Logging com `slog` JSON (`slog.Error("falha ao ...", "error", err)`); tracing via `internal/observability`.
- **Configuração:** variáveis de ambiente lidas e validadas em `internal/config/config.go`. Nova config = `getEnv` + validação explícita; nunca default para valor sensível.
- **Migrations:** sempre par `000NNN_*.up.sql` / `.down.sql` via golang-migrate, sequência sem buracos. Não edite migration já aplicada — crie outra.
- **Protobuf:** `.proto` em `<serviço>/proto/`, gerados para `<serviço>/internal/pb/` com `buf`. Contratos compartilhados são **copiados** em mais de um serviço (ex.: `catalog`/`inventory` dentro de `purchasing`); ao mudar um contrato, sincronize todas as cópias e regenere os pb.go de cada serviço.
- **Nomes:** identificadores em inglês, **inclusive nomes de funções de teste** (`TestCreatePurchase_SupplierNotFound`); textos de casos de tabela, mensagens e logs em português. Campos `safra` nos protos/tabelas antigos são legado — mantenha onde já existem, use `harvest` em contrato novo.
- **Testes:** cada caso de tabela muda **uma** coisa em relação a um `valid()` realmente válido — senão o teste passa pelo motivo errado. `*_test.go` ao lado do código, mocks em `fakes_test.go`, integração com `testcontainers` + golang-migrate apontando para `../../migrations`. Se o Docker não estiver disponível, diga isso em vez de pular silenciosamente.
- **Serviço novo:** comece copiando `service-template/` e espelhe `deploy/service-template/`.

## Como validar

Não existe comando único na raiz. Rode a partir da raiz do repo (sem `go.work`, use `go -C`):

```sh
go -C <serviço> vet ./...
go -C <serviço> test ./...
go -C <serviço> build ./...
```

Se mexeu em contrato: `cd <serviço>/proto && buf lint && buf generate` e confira o diff dos `.pb.go`.
Se mexeu no frontend: `npm --prefix frontend run build`.

No OpenCode existem atalhos: `/check <serviço>`, `/review`, `/proto <serviço>` e `/contexto <assunto>`, além do subagente somente leitura `reviewer`.

## Fluxo de trabalho esperado

1. **Entender:** leia os documentos de contexto aplicáveis (`requisitos`, `modelo-dados`, ADRs, estado no `TODO.md`).
2. **Anunciar:** diga quais arquivos pretende tocar e por quê; sinalize mudanças de contrato entre serviços antes de fazê-las.
3. **Implementar:** um serviço por vez, com testes junto.
4. **Validar:** rode os comandos acima e reporte falhas com o comando exato.
5. **Fechar:** se concluiu um item do `TODO.md`, marque `- [x]` com nota curta. Relate o que mudou e o que ficou pendente. Não commite sem pedir.
