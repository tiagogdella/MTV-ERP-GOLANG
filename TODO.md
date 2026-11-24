# TODO — ERP Arroz (MTV) — Microsserviços Go+gRPC

## 📖 Como usar este TODO

Este é um **documento vivo**. Conforme eu completo um item, marco `- [x]`. Não preciso seguir a ordem à risca dentro de uma fase, mas **a ordem entre fases importa** (ex: não dá pra fazer inventory antes de catalog, nem E2E antes dos serviços existirem).

Convenções:
- `- [ ]` tarefa pendente / `- [x]` tarefa concluída
- Itens marcados com **📚 Estudar:** trazem o conceito-chave a pesquisar antes de implementar — não precisa dominar o assunto, só entender o suficiente pra tomar a decisão de design.
- Cada item foi pensado pra caber numa sessão de 2-4h. Se um item crescer muito na prática, é sinal de que ele deveria virar dois — quebre e documente aqui.
- Sem prazo. O objetivo é aprender bem feito e ter algo apresentável no fim do ano, não correr.
- Seção **Decisões em aberto (hotspots)** no fim é pra perguntas de negócio — não trave o código por causa delas, documente a suposição assumida e sigualiante.

---

## 🗺️ Fase 1 — Planejamento e modelagem

### Event storming e bounded contexts
- [x] Fazer event storming do fluxo completo (compra → recebimento → estoque → venda → expedição → financeiro → fiscal) num quadro (Miro/FigJam/papel mesmo)
  *(feito em formato diferente do previsto — RF/RN/RNF em vez de quadro de event storming clássico, ver `docs/requisitos.md`; cobre o mesmo objetivo de entender o fluxo antes de modelar contextos)*
- [x] Definir os bounded contexts do MVP (auth, catalog, inventory, purchasing, gateway) e desenhar um diagrama de contexto simples (C4 Context)
  *(ver `docs/contexto-c4.md` — inclui a relação com RabbitMQ/inventory e os contextos pós-MVP como caixa separada; era NATS, atualizado em 2026-08-27 — ver ADR-0009)*
- [ ] Listar os eventos de domínio principais que vão trafegar via RabbitMQ (ex: `MercadoriaRecebida`, `LoteCriado`, `EstoqueAtualizado`) — só a lista, sem payload ainda
  *(lista antiga ficou desatualizada pelas decisões de compra/venda — revisar contra `docs/requisitos.md` antes de fechar, ex: `MercadoriaRecebida` virou `CompraLançada`)*

### ADRs iniciais
- [x] Criar pasta `docs/adr/` e escrever ADR-0001: "Por que microsserviços + gRPC" (formato Michael Nygard: Title, Status, Context, Decision, Consequences)
- [x] ADR-0002: "Por que database-per-service"
- [x] ADR-0003: "Por que NATS para mensageria assíncrona"
  📚 Estudar: at-least-once vs exactly-once delivery — por que isso importa pro evento de recebimento de mercadoria
  *(superada por ADR-0009 em 2026-08-27 — projeto trocou pra RabbitMQ, motivo de aprendizado/currículo)*
- [x] ADR-0009 (novo): "RabbitMQ para mensageria assíncrona (substitui ADR-0003)"
- [x] ADR-0004: "Kg como unidade canônica de estoque — conversões acontecem na borda"
- [x] ADR-0008 (novo, não previsto originalmente): "Operações modelam fato consumado, não estado pendente, por padrão" — princípio descoberto ao decidir os fluxos de compra/venda, ver `docs/adr/0008-fato-consumado-sem-estado-pendente.md`

### Modelagem de unidades de comercialização
- [x] Desenhar (papel/diagrama) o modelo de dados de `UnitOfMeasure`: fardo 30kg, fardo 10kg, pacote 5kg, pacote 1kg, saco 25kg, saco 50kg, saco 60kg, granel — cada unidade com peso-base em kg
  *(ver `docs/modelo-dados.md` — entidade `CATALOG_UNIT`)*
- [x] Definir a regra de conversão: toda unidade tem um `fator_conversao_kg`; estoque interno sempre em kg; conversão só acontece na entrada (compra) e saída (venda/expedição)
  *(definido em `docs/requisitos.md` — RF-CAT-6, RNF5; inclui a regra extra de fator travado após uso, corrige criando unidade nova)*
- [x] Documentar essa modelagem num ADR-0005: "Unidade de comercialização e conversão para kg"

### Modelagem de lote (rastreabilidade)
- [x] Desenhar o modelo de dados de `Lot`: código do lote, safra, fornecedor de origem, data de recebimento, quantidade em kg, produto associado
  *(ver `docs/modelo-dados.md` — entidade `INVENTORY_LOT`)*
- [x] Documentar a regra de negócio explícita: **não existe estoque sem lote associado** — toda movimentação de estoque referencia obrigatoriamente um lote
  *(documentado em `docs/requisitos.md` — RF-PUR-1/RN3, RF-INV-1/RN1, RF-INV-4/RN2, reforçado em RF-INV-5)*
- [x] Escrever ADR-0006: "Rastreabilidade por lote é premissa obrigatória do modelo de dados" — justificar com o requisito de negócio (safra, origem, rastreio)

### Modelagem de dados alto nível
- [x] Desenhar diagrama entidade-relacionamento simplificado dos 4 serviços de domínio (catalog, inventory, purchasing + auth) mostrando como os IDs cruzam entre bounded contexts (sem FK cross-database — anotar que a referência é lógica, não física)
  📚 Estudar: como referenciar entidades entre bounded contexts sem FK física (ID como referência fraca + validação assíncrona/eventual)
  *(ver `docs/modelo-dados.md` — mesmo diagrama cobre esse item e os dois de UnitOfMeasure/Lot acima, são zooms do mesmo modelo)*

### Fluxos de usabilidade
*(adicionado em 2026-08-24 — validar o fluxo humano de cada RF antes de desenhar tela ou escrever código, usando `docs/requisitos.md` como base; concluído em 2026-08-24, ver `docs/fluxos-usabilidade.md`)*
- [x] Desenhar (Mermaid `flowchart`) o fluxo de uso de "Lançar compra" (RF-PUR-1)
- [x] Desenhar o fluxo de "Cadastrar pedido de venda" (RF-VEN-1) e "Faturar pedido de venda" (RF-VEN-2) — incluir o caso de quantidade faturada divergente do pedido
- [x] Desenhar o fluxo de cadastro de produto e unidade de comercialização (RF-CAT-1, RF-CAT-6)
- [x] Desenhar o fluxo de consulta de estoque e rastreabilidade de lote (RF-INV-3, RF-INV-5)
- [x] Desenhar o fluxo de login e sessão (RF-AUTH-2, RF-AUTH-3) — adicionado durante a validação, tela mínima da Fase 5 que não tinha entrado na lista original
- [x] Revisar os fluxos desenhados contra `docs/requisitos.md` — todo RF relevante ao MVP tem fluxo correspondente ou foi marcado como dispensável por repetir padrão já coberto (ver seção "Revisão final" em `docs/fluxos-usabilidade.md`)

### Design de interface (Claude Design)
*(adicionado em 2026-08-24 — só começa depois dos fluxos de usabilidade acima, pra não gerar tela genérica desgarrada do fluxo real; concluído em 2026-08-25)*
- [x] Escrever prompt para o Claude Design cobrindo: papéis (admin/operador), telas do MVP, o fluxo de cada uma (baseado nos fluxos acima) e o contexto de uso (ferramenta interna, poucos usuários simultâneos, prioridade em densidade de informação e velocidade de digitação sobre estética)
  *(feito direto como canvas, sem prompt intermediário — ver nota abaixo)*
- [x] Gerar o design e revisar contra os fluxos desenhados
  *(protótipo clicável com as 6 telas do MVP, publicado como Artifact — login, lançar compra, pedido de venda, faturar venda, cadastrar produto, consultar estoque)*
- [x] Ajustar `docs/requisitos.md` ou os fluxos se o design revelar alguma lacuna de regra de negócio
  *(nenhuma lacuna nova — desenhar as telas confirmou que os fluxos já validados cobriam o necessário)*

---

## 🏗️ Fase 2 — Fundação técnica

### Template reutilizável de microsserviço
- [x] Criar repositório/diretório `service-template` com estrutura de pastas padrão Go (cmd/, internal/, pkg/, migrations/, proto/)
  📚 Estudar: Standard Go Project Layout — o que faz sentido adotar e o que é exagero pro nosso caso
- [x] Configurar `go.mod`, Makefile básico (build, test, run, lint) no template
  *(Makefile com os 4 alvos desde o início; `go.mod` ganhou grpc/gorm/otel como deps diretas em 2026-09-14, durante o resync do template)*
- [x] Adicionar setup de log/slog estruturado (JSON handler) como padrão do template
- [x] Adicionar setup de config via env vars (sem lib externa pesada — usar stdlib `os.Getenv` + struct de config validada na inicialização)
- [x] Adicionar healthcheck básico (endpoint/RPC de liveness e readiness)
- [x] Adicionar Dockerfile multi-stage padrão (build Go estático + imagem final mínima, ex: distroless ou alpine)
  *(imagem final ~18.5MB, distroless — vs quase 1GB da imagem golang usada só pra compilar)*
- [x] Adicionar setup base do OpenTelemetry (tracer provider + exporter) no template
  📚 Estudar: OpenTelemetry Go SDK — diferença entre TracerProvider, Exporter e Span; como instrumentar gRPC automaticamente com interceptors
  *(feito em 2026-09-14 — `internal/observability/tracing.go`: Resource + Exporter OTLP gRPC (`otlptracegrpc`, lê `OTEL_EXPORTER_OTLP_ENDPOINT`, precisa do esquema `http://` senão falha silencioso) + TracerProvider registrado global + propagator `TraceContext`. Retrofit no auth-service também, não só no template)*
- [x] Adicionar setup base do Prometheus (endpoint `/metrics` com client_golang) no template
- [x] Adicionar interceptors gRPC padrão (logging, recovery de panic, tracing) no template
  📚 Estudar: gRPC interceptors (unary e stream) — como compor múltiplos interceptors numa chain
  *(feito em 2026-09-14 — `internal/interceptors/recovery.go` (recupera panic, vira `codes.Internal`) e `logging.go` (método/duração/código por chamada), encadeados via `grpc.ChainUnaryInterceptor`. Tracing por request via `otelgrpc.NewServerHandler()` como `grpc.StatsHandler`, não como interceptor manual — é o padrão atual da lib)*

### Setup de infraestrutura do projeto

> **Decisão (2026-08-26):** confirmado (via SSH no servidor) que a empresa MTV **tem sim um cluster Kubernetes real** — `k3s` rodando no servidor (`tiagoserver`), com Prometheus, Grafana, node-exporter e cAdvisor já ativos via Docker no mesmo host. Primeira suposição (de que não existia) estava errada — bom ter conferido antes de montar tudo num cluster local à toa. Falta só resolver o acesso ao `kubectl` a partir da máquina de desenvolvimento (ver primeiro item abaixo).

- [x] Resolver acesso ao `kubectl` a partir da máquina de dev (copiar kubeconfig do k3s, ver se a API do k3s está acessível pela rede ou só via SSH/túnel)
  *(API do k3s acessível direto pela rede local, sem túnel — kubeconfig copiado do servidor pra `~/.kube/config`, fora do git)*
- [x] Criar namespace Kubernetes dedicado pro projeto no cluster
  *(namespace `mtv-erp`, definido em `deploy/base/namespace.yaml`; namespace `comprassularroz` já existente no cluster não foi tocado)*
- [x] Criar manifests base (Deployment, Service, ConfigMap, Secret) genéricos reutilizáveis por serviço
  *(em `deploy/service-template/` — Deployment/Service/ConfigMap aplicados e validados no cluster real; Secret fica como molde documentado, sem segredo real ainda)*
- [x] Configurar PostgreSQL no k8s (um banco por serviço) — decidir: operator (ex: CloudNativePG) ou StatefulSet simples
  📚 Estudar: database-per-service na prática — isolamento de credenciais, backup por banco
  *(decisão: StatefulSet simples, sem operator — RNF7 não justifica a complexidade de failover/backup automático. Primeiro banco criado: `auth-db`, em `deploy/auth-db/`, credenciais via Secret criado imperativamente, nunca commitado)*
- [x] ~~Deployar NATS no cluster~~ — SUPERADO, ver item abaixo
  *(Deployment + Service ficaram em `deploy/nats/`, validado via /varz — mas a decisão de mensageria mudou pra RabbitMQ em 2026-08-27, ver ADR-0009. Manifests antigos ainda não removidos do cluster.)*
- [x] Deployar RabbitMQ no cluster (modo standalone, sem clustering — não precisa de HA no MVP) — substitui o item do NATS acima
  📚 Estudar: RabbitMQ — conceitos de exchange, queue, binding, virtual host
  *(Deployment + Service em `deploy/rabbitmq/`, imagem `rabbitmq:3.13-management` com UI web na porta 15672; NATS removido do cluster e da pasta `deploy/`)*
- [x] Validar que Prometheus/Grafana já rodando no servidor conseguem fazer scrape de um pod de teste
  *(feito em 2026-09-08 com o próprio auth-service. Prometheus roda como container Docker fora do k3s (rede `monitoring_default`, sem k8s SD), então: Service `NodePort` dedicado `auth-service-metrics` (`deploy/auth-service/service-metrics.yaml`, nodePort 30080) expõe o `/metrics` do pod; job estático `auth-service` no `prometheus.yml` do servidor apontando pra `172.18.0.1:30080` (gateway da bridge = host). Target UP, reload via `docker kill --signal=HUP prometheus`)*

### CI/CD básico
- [x] Escolher e configurar pipeline de CI (GitHub Actions ou similar) rodando lint + testes a cada push
  *(`.github/workflows/ci.yml`, escopo hoje só cobre `service-template` — quando o `auth-service` nascer, vira matrix strategy ou job duplicado)*
- [x] Adicionar build de imagem Docker automatizado no CI
  *(sem push pra registro ainda — só valida que o Dockerfile builda)*
- [x] Documentar (README) o fluxo de deploy manual pro k8s da empresa (sem CD automático ainda — over-engineering pro estágio atual)
  *(ver `docs/deploy.md` — inclui as pegadinhas descobertas na prática: `/tmp` isolado por SSH, imagePullPolicy, rollout restart com tag `:latest`)*

### Ferramentas de desenvolvimento
*(decisão revista em 2026-08-27: GORM no lugar de sqlc como camada de acesso a dados — recomendação do professor, banco continua Postgres; `golang-migrate` mantido para migrations versionadas em vez do `AutoMigrate` do GORM, pra não depender de inferência de schema em produção)*
- [x] Instalar e configurar `golang-migrate` no template (comando padrão pra criar/rodar migrations)
  *(feito em 2026-09-10 — `migrate` CLI instalado (`go install .../migrate/v4/cmd/migrate`), `service-template/migrations/README.md` documenta a convenção de nomes e os comandos `create`/`up`/`version`)*
- [x] Instalar e configurar `GORM` no template (conexão com Postgres via driver `gorm.io/driver/postgres`, structs de modelo por serviço)
  *(feito direto no `auth-service`, não no template vazio — mesmo raciocínio já usado pro `buf`. `internal/db/models.go` (struct User) + `internal/db/db.go` (Connect), `DATABASE_URL` no Config. Conexão testada de verdade contra o `auth-db` no cluster)*
  📚 Estudar: GORM — Active Record vs Data Mapper, `AutoMigrate` vs migrations versionadas, N+1 em preload de associações
- [x] Instalar `buf` e configurar `buf.gen.yaml` pra geração de código Go a partir de `.proto`
  📚 Estudar: Buf — lint de proto, breaking change detection, geração de código
  *(feito em 2026-09-10 — `service-template/proto/` com `buf.yaml` (lint `STANDARD`) + `buf.gen.yaml`, gera `example.v1` pra `internal/pb/`. Mesmo padrão aplicado no `auth-service`, migrado de `DEFAULT` pra `STANDARD` e de `auth` pra `auth.v1` no mesmo lote de trabalho)*

---

## 🔐 Fase 3 — Primeiro serviço (auth-service)

### Modelagem e proto
- [x] Definir entidades mínimas: `User`, `Role` (ex: admin, operador, financeiro — só o suficiente pro MVP)
  *(já decidido em `docs/modelo-dados.md`: sem tabela Role separada, é campo string em User — admin/operador, ver RF-AUTH-1/RN1)*
- [x] Escrever `auth.proto` com RPCs: `Login`, `ValidateToken`, `CreateUser`
  📚 Estudar: protobuf schema evolution — regras de compatibilidade (campos novos sempre opcionais, nunca reaproveitar número de campo removido)
- [x] Gerar código Go a partir do proto com buf
  *(`buf.yaml`/`buf.gen.yaml` em `auth-service/proto/`, gera pra `internal/authpb/`; `go build ./...` compilando limpo)*

### Implementação
- [x] Clonar o service-template pra `auth-service`
- [x] Criar migration inicial (tabela `users`, `roles`)
  *(só `users` — sem tabela `roles` separada, `role` é coluna texto, já decidido em `docs/modelo-dados.md`. Aplicada de verdade contra o `auth-db` no cluster via `golang-migrate`)*
- [x] Implementar acesso a dados com GORM (create user, find by email, etc.)
  *(`internal/db/users.go` — `UserRepository.Create`/`FindByEmail`. Item ficou órfão sem marcar de uma sessão anterior — já estava implementado e coberto pelo teste de integração)*
- [x] Implementar hash de senha (bcrypt via stdlib-adjacent lib, ex: `golang.org/x/crypto/bcrypt`)
  *(`internal/auth/password.go` — HashPassword/CheckPassword. Testado de ponta a ponta: hash real gravado no `auth-db`, confirmado via psql)*
- [x] Implementar geração e validação de JWT
  *(`internal/auth/jwt.go` — GenerateToken/ValidateToken, HS256. Assinatura simétrica é suficiente porque só o auth-service assina e valida — os outros serviços nunca verificam token sozinhos, sempre via RPC ValidateToken, RF-AUTH-3. Testado gerando e validando de volta, claims batendo)*
  📚 Estudar: JWT — claims padrão (exp, iat, sub), assinatura HS256 vs RS256, onde guardar a chave secreta
- [x] Implementar RPC `Login` (valida credenciais, retorna token)
- [x] Implementar RPC `ValidateToken` (usado pelos outros serviços via gRPC)
- [x] Implementar RPC `CreateUser` (admin cria novos usuários)
  *(`internal/grpcserver/server.go` — os três implementados e testados de ponta a ponta via grpcurl contra o servidor rodando de verdade: CreateUser → Login → ValidateToken, token e claims batendo. Servidor gRPC roda numa goroutine junto do HTTP de healthcheck/metrics, cfg.GRPCPort)*

### Qualidade e observabilidade
- [x] Escrever testes unitários das regras de negócio (hash, validação de token)
  *(`internal/auth/password_test.go` e `jwt_test.go` — cobre hash/verificação de senha e geração/validação de token, incluindo o caso de segredo errado)*
- [x] Escrever teste de integração do fluxo de login (contra banco real via testcontainers ou docker-compose)
  *(`internal/grpcserver/login_test.go` — sobe Postgres real via testcontainers, roda a migration de verdade, cria usuário e chama `server.Login` direto. Debugou um problema clássico de timing: Postgres reinicia sozinho na primeira subida, precisa esperar a 2ª ocorrência do log "ready to accept connections")*
  📚 Estudar: testcontainers-go — como subir Postgres descartável pra teste de integração
- [x] Validar que métricas Prometheus aparecem no Grafana pro auth-service
  *(feito em 2026-09-08 — datasource Prometheus já provisionado no Grafana (`http://prometheus:9090`); no Explore a query `promhttp_metric_handler_requests_total{job="auth-service"}` plota série do pod deployado. Depende do job de scrape configurado no item da Fase 2)*
- [x] Validar que traces do auth-service aparecem no backend de tracing configurado
  *(feito em 2026-09-14 — backend é Jaeger all-in-one, container Docker novo no servidor (`monitoring/docker-compose.yml`, junto do Prometheus/Grafana), UI em `192.168.1.44:16686`, OTLP gRPC na 4317. `OTEL_EXPORTER_OTLP_ENDPOINT` adicionado no ConfigMap do auth-service. Chamadas reais (`CreateUser`, `Login`) feitas contra o pod deployado via `grpcurl` — traces apareceram no Jaeger na hora, um span por RPC)*
- [x] Escrever README do serviço (o que faz, como rodar local, variáveis de ambiente)
  *(feito em 2026-09-08 — `auth-service/README.md`, em inglês: o que faz, os 3 RPCs, portas, tabela de env vars, passo a passo pra rodar local (Postgres + migrate + make run), make targets, testes, `buf generate`, ponteiro pro deploy)*

### Deploy
- [x] Escrever manifests k8s específicos do auth-service (a partir dos genéricos da Fase 2)
  *(feito em 2026-09-08 — `deploy/auth-service/` com configmap (ENVIRONMENT/PORT/GRPC_PORT), service (portas http 8080 + grpc 9090), deployment (envFrom config+secret, probes /healthz e /readyz, `imagePullPolicy: IfNotPresent`) e secret.yaml como molde comentado. Commit `e35ad2d`)*
- [x] Deployar auth-service no cluster e validar healthcheck respondendo
  *(feito em 2026-09-08 — primeiro deploy do auth-service no k3s. Secret `auth-service-secret` criado fora do git (`JWT_SECRET` + `DATABASE_URL` apontando pro Service `auth-db`). Pipeline manual do `docs/deploy.md`: build → save → scp → `k3s ctr images import` → `kubectl apply`. Pod 1/1 Running, `/healthz` e `/readyz` = 200)*
- [x] Testar login end-to-end via `grpcurl` contra o serviço deployado
  *(feito em 2026-09-08 — servidor sem reflection, então `grpcurl -import-path auth-service/proto -proto auth.proto`. Fluxo CreateUser → Login → ValidateToken contra o pod: token gerado e validado, `valid: true` com `userId`/`role` batendo. Usuário de teste `e2e@mtv.com.br` ficou no `auth-db` do cluster)*

---

## 📦 Fase 4 — Serviços seguintes (clonando o template)

### catalog-service
- [x] Clonar template pra `catalog-service`
  *(feito em 2026-09-15 — `cp -r service-template catalog-service` + módulo renomeado (`mtv-erp/catalog-service`) em todos os `.go` via `sed`, proto de exemplo removido, `go build`/`vet` limpos)*
- [x] Modelar entidade `Product` (tipo/marca de arroz — ex: tipo 1, tipo 2, parboilizado, integral)
  *(`internal/db/models.go`/`products.go` — `id`, `name`, `active` (soft delete, RF-CAT-2). `ProductRepository.Create`/`ListActive`/`Deactivate`, sem `Delete` de verdade)*
- [x] Modelar entidade `UnitOfMeasure` com os valores definidos na Fase 1 (fardo 30kg, fardo 10kg, pacote 5kg, pacote 1kg, saco 25kg, saco 50kg, saco 60kg, granel) e campo `peso_base_kg`
  *(`ConversionFactorKg` como `decimal.Decimal` (shopspring/decimal, não float64 — evita erro de arredondamento), coluna `NUMERIC(12,4)`. Sem método de update no repositório — trava depois de criado é garantido pela ausência do caminho de código, não por constraint de banco, conforme RF-CAT-6/RN2)*
- [x] Implementar mecanismo de conversão: função/método que recebe quantidade + unidade e retorna quantidade em kg (e o inverso, kg → unidade de venda)
  *(`internal/db/conversion.go` — `UnitOfMeasure.ToKg`/`FromKg`, usando `.Mul`/`.Div` do decimal. 3 testes unitários: caso normal, fração, e ida-e-volta `FromKg(ToKg(x)) == x` com valor fracionário — prova que a precisão do decimal se mantém)*
- [x] Escrever proto `catalog.proto` (RPCs: CRUD de Product, CRUD/list de UnitOfMeasure, RPC de conversão)
  *(feito em 2026-09-16 — `proto/catalog/v1/catalog.proto`, pacote `catalog.v1` desde o início (sem precisar migrar depois, como o auth). `CreateProduct`/`ListProducts`/`DeactivateProduct`, `CreateUnitOfMeasure`/`ListUnitsOfMeasure`, `ConvertToKg`/`ConvertFromKg` espelhando os métodos Go. Fatores decimais trafegam como `string` no proto — protobuf não tem tipo decimal nativo, evita perder a precisão do `shopspring/decimal` na rede. `buf lint` limpo, gerado em `internal/pb/catalog/v1/`)*
- [x] Migrations + modelos GORM (products, units_of_measure)
  *(`migrations/000001_create_products_table.*` e `000002_create_units_of_measure_table.*`, aplicadas e revertidas contra Postgres real — `up`/`down` testados)*
- [x] Implementar RPCs e testes unitários (especial atenção nos testes de conversão de unidade — casos de borda tipo fração de kg)
  *(feito em 2026-09-16 — `internal/grpcserver/server.go`: os 7 RPCs (`CreateProduct`, `ListProducts`, `DeactivateProduct`, `CreateUnitOfMeasure`, `ListUnitsOfMeasure`, `ConvertToKg`, `ConvertFromKg`), registrados no `main.go`. Achado no caminho: `UnitOfMeasure` precisou de `TableName() string` — o GORM adivinha nome de tabela pluralizando a struct (`unit_of_measures`), que não batia com a migration (`units_of_measure`); `Product` só funcionou por coincidência. Teste de integração (`catalog_test.go`, testcontainers) cobre o fluxo completo create→convert→list→deactivate→list. Validado também na mão via `grpcurl` com reflection. Primeira adoção do `testify` (`assert`/`require`) no projeto — só em testes novos daqui pra frente, os antigos (auth-service, `conversion_test.go`) ficam com `testing` puro, decisão deliberada de não misturar refactor de estilo com trabalho novo)*
- [x] Seed de dados inicial (as unidades padrão já listadas, alguns produtos de exemplo)
  *(feito em 2026-09-16 — `migrations/000003_seed_catalog_data.{up,down}.sql`: as 8 unidades da Fase 1 (fardo 30/10kg, pacote 5/1kg, saco 25/50/60kg, granel com fator 1 — vende direto em kg) + 5 produtos de exemplo mais realistas que o mínimo (incluindo subprodutos: resíduo e farelo de arroz). `down` remove só as linhas por nome, não dá DROP — cada migration desfaz só o que ela própria fez. Testado up+down em sequência com as 3 migrations juntas)*
- [x] Deploy no k8s + validação de métricas/traces (deve ser mais rápido que o auth-service, já que o template está validado)
  *(feito em 2026-09-16 — `deploy/catalog-db/` e `deploy/catalog-service/` copiados de `auth-db`/`auth-service` via `cp`+`sed` (nomes trocados em lote). Imagem no ghcr.io (camadas reaproveitadas do `auth-service`, mesma base). Achado no caminho: senha gerada com `openssl rand -base64` continha `+`, que quebra dentro de uma DATABASE_URL — trocado pra `-hex` (só `0-9a-f`, sempre seguro em URL) e banco recriado. Pod rodando, 8 unidades + 5 produtos do seed confirmados via grpcurl contra o pod real, conversão testada (3×25=75kg). Prometheus com job novo (`catalog-service` → NodePort `30081`) confirmado `UP`; traces das chamadas reais aparecendo no Jaeger. Deploy inteiro (da imagem pronta até validado) bem mais rápido que o do auth-service, como esperado)*

*(reaberto em 2026-09-24 — `CATALOG_SUPPLIER` já estava desenhado em `docs/modelo-dados.md` desde a Fase 1, mas nunca virou tarefa aqui. Achado ao planejar o purchasing-service: RF-PUR-1/RN2 exige "compra deve referenciar um fornecedor cadastrado", e não existe cadastro de fornecedor em lugar nenhum do código. Bloqueia o purchasing-service, então entra antes dele.)*
- [x] Modelar entidade `Supplier` (fornecedor — `id`, `nome`, `documento`, `endereco`, `active`), campos simples conforme `docs/modelo-dados.md` (sem separar CNPJ/CPF/IE por tipo de pessoa, mais simples que a leitura literal de RF-CAT-4)
  *(feito em 2026-09-24 — `internal/db/models.go`/`suppliers.go`, mesmo molde do `Product`: `SupplierRepository.Create`/`ListActive`/`Deactivate`, sem `Delete` de verdade. Não precisou de `TableName()` — `Supplier` pluraliza certo pra `suppliers` sozinho)*
- [x] Migration + modelo GORM (`suppliers`)
  *(feito em 2026-09-24 — `migrations/000004_create_suppliers_table.{up,down}.sql`, mesmo estilo do `products`)*
- [x] Adicionar RPCs no `catalog.proto`: `CreateSupplier`, `ListSuppliers`, `DeactivateSupplier` (mesmo padrão de `Product` — soft delete, sem `Delete` de verdade)
  *(feito em 2026-09-24 — `buf lint` limpo, gerado em `internal/pb/catalog/v1/`)*
- [x] Implementar RPCs + testes (mesmo padrão de integração com testcontainers)
  *(feito em 2026-09-24 — os 3 RPCs em `internal/grpcserver/server.go`, `NewServer` agora recebe `supplierRepo` como terceiro argumento (`main.go` atualizado). Fluxo create→list→deactivate→list adicionado no `TestCatalogServiceIntegration` existente. Achado no caminho: o assert antigo do `Product` (`require.Len(listResp.Products, 1)`) estava quebrado desde que a migration de seed (000003) foi criada — banco de teste nunca foi realmente vazio, tinha 5 produtos de seed + o criado no teste = 6, não 1. Corrigido pra checar por ID específico (`containsProductID`) em vez de contagem total, resistente a seed data. Bug pré-existente, não relacionado ao Supplier, só nunca tinha sido notado porque o teste não rodava de novo desde 2026-09-16)*
- [x] Deploy: nova migration precisa rodar contra o banco já em produção (`catalog-db`), depois rebuild + rollout da imagem
  *(feito em 2026-09-24 — migration `000004` aplicada contra `catalog-db` via port-forward, imagem rebuildada/pushada, `rollout restart` (sem `apply` na pasta, pra não repetir a cilada do secret do inventory). `CreateSupplier` confirmado via `grpcurl` contra o pod real, `active: true`)*

*(reaberto de novo em 2026-09-24 — ainda no mesmo dia: pro `purchasing-service` validar `supplier_id`/`product_id` antes de lançar uma compra, precisa de `GetSupplier`/`GetProduct` por ID, que não existiam — só tinha `List`. Sem FK física entre bancos (ADR-0002), essa validação é responsabilidade da aplicação, não do banco.)*
- [x] Adicionar `FindByID` em `ProductRepository`/`SupplierRepository` + RPCs `GetProduct`/`GetSupplier` no `catalog.proto`, implementados com `codes.NotFound` (não erro genérico — adiantando o padrão que a Fase 5 já exige)
  *(feito em 2026-09-24 — testado no `TestCatalogServiceIntegration`: caso feliz (acha e confere os dados) + caso `NotFound` (UUID aleatório) pros dois. `buf lint` limpo)*
- [x] Redeploy do catalog-service com o `GetProduct`/`GetSupplier` novos (mesmo fluxo: rebuild + push + rollout restart, sem migration dessa vez — não mudou schema)
  *(feito em 2026-09-24 — `GetSupplier` confirmado via `grpcurl` contra o pod real: `NotFound` pra ID inválido, dados certos pro ID real)*

### inventory-service
- [x] Clonar template pra `inventory-service`
  *(feito em 2026-09-17 — mesmo processo do catalog-service: `cp -r` + módulo renomeado via `sed` em todos os `.go`, proto de exemplo removido, build/vet/test limpos)*
- [x] Modelar entidade `Lot` (código, safra, fornecedor de origem, data de recebimento, quantidade em kg, produto associado — produto referenciado por ID lógico do catalog-service)
  *(feito em 2026-09-17 — `internal/db/models.go`: `ProductID`/`PurchaseItemID` são referência lógica (outro serviço/banco, sem FK física, ADR-0002) — fornecedor não é campo direto, chega-se nele via `PurchaseItemID` → a compra, evita duplicar dado. `ReceivedAt` com `gorm:"type:date"` — só a data, sem hora, como o modelo pede)*
- [x] Modelar entidade `StockMovement` (tipo: entrada/saída, quantidade em kg, lote associado, timestamp, origem do movimento)
  *(`LotID` é FK **física** de verdade (`REFERENCES lots(id)` na migration) — diferente do `Lot`, porque `StockMovement` e `Lot` moram no mesmo banco. Testado: insert com `lot_id` inventado é rejeitado pelo Postgres, prova que a FK está ativa)*
- [x] Implementar validação de domínio explícita: **rejeitar qualquer movimentação de estoque sem lote associado** (regra de negócio, não só constraint de banco)
  *(feito em 2026-09-17 — `RegisterMovement` chama `lotRepo.FindByID` **antes** de gravar; se não achar, devolve `codes.NotFound` com mensagem clara, em vez de deixar a FK do Postgres estourar um erro genérico. Validado na mão via grpcurl)*
  📚 Estudar: onde colocar validação de invariante de domínio em Go — validação na camada de serviço vs constraint NOT NULL no banco (fazer as duas, mas a de domínio é a que dá erro de negócio claro)
- [x] Escrever proto `inventory.proto` (RPCs: CreateLot, RegisterMovement, GetStockByProduct, GetLotDetails)
  *(feito em 2026-09-17 — `proto/inventory/v1/inventory.proto`, pacote `inventory.v1` desde o início. `GetLotDetails` devolve o lote + todas as movimentações + saldo calculado (cobre RF-INV-5 de uma vez); `GetStockByProduct` só o total agregado em kg. Valores decimais como `string`, mesmo padrão do catalog. `buf lint` limpo, gerado em `internal/pb/inventory/v1/`)*
- [x] Migrations + modelos GORM (lots, stock_movements)
  *(migrations/000001_create_lots_table e 000002_create_stock_movements_table, aplicadas e revertidas contra Postgres real, nessa ordem por causa da FK. `LotRepository` (Create/FindByID) e `StockMovementRepository` (Create/ListByLot))*
- [x] Implementar RPCs com a validação de lote obrigatório
  *(feito em 2026-09-17 — os 4 RPCs (`CreateLot`, `RegisterMovement`, `GetStockByProduct`, `GetLotDetails`) em `internal/grpcserver/server.go`, registrados no `main.go`. Decisão de design: `quantity_kg` da movimentação é **assinado** (positivo entrada, negativo saída/ajuste-pra-baixo) — saldo é soma direta, `type` fica só como metadado descritivo, não determina o sinal. Testado de ponta a ponta via grpcurl contra Postgres real: CreateLot → 2 movimentações → saldo 700 (1000-300) certo em `GetLotDetails` e `GetStockByProduct`)*
- [x] Testes unitários da regra "sem lote não existe estoque" (caso de erro esperado)
  *(feito em 2026-09-23 — `internal/grpcserver/inventory_test.go`, `TestRegisterMovement_SemLoteFalha`, mesmo padrão do catalog-service: testcontainers + Postgres real + migrations aplicadas de verdade. Confirma que `RegisterMovement` com `lot_id` inexistente devolve `codes.NotFound`, não erro genérico)*
- [x] Testes de consulta de saldo de estoque agregado por produto (soma de lotes)
  *(feito em 2026-09-23 — `TestGetStockByProduct_SomaVariosLotes`: 2 lotes do mesmo produto, movimentações em cada um, confirma que `GetStockByProduct` soma através dos lotes (1000 - 300 + 500 = 1200), não só dentro de um lote)*
- [x] Deploy no k8s + validação de métricas/traces
  *(feito em 2026-09-23 — `deploy/inventory-db/` e `deploy/inventory-service/` copiados de `catalog-db`/`catalog-service` via `cp`+`sed`, NodePort de métricas `30082`. Achado no caminho: `kubectl apply -f deploy/inventory-service/` aplica a pasta inteira, inclusive o `secret.yaml` (que é só molde de exemplo com senha `SENHA`) — isso sobrescreveu o Secret real criado na mão e quebrou a conexão com o banco (`password authentication failed`). Corrigido recriando o secret e documentado o aviso em `docs/deploy.md` (aplicar arquivos específicos, nunca a pasta inteira, quando o secret real já existe). Pod `Running` 1/1, `/healthz` OK, job `inventory-service` adicionado no `prometheus.yml` do servidor (`172.18.0.1:30082`) e confirmado `UP` em `/targets`)*

### purchasing-service
*(atualizado em 2026-08-24 — sem "pedido de compra" como entidade separada, ver RF-PUR-1 em `docs/requisitos.md`: compra é lançada num único passo)*
*(corrigido em 2026-09-24 — a descrição abaixo estava simplificada demais: RF-PUR-1/RN1 é "fornecedor + **um ou mais** produtos", não um produto só. `docs/modelo-dados.md` já desenhava isso como duas entidades desde a Fase 1 — `Purchase` (cabeçalho) 1:N `PurchaseItem` (linha por produto) — e o `inventory-service.Lot.PurchaseItemID` já pressupõe isso. Fornecedor agora existe de verdade: `Supplier` no catalog-service, feito hoje)*
- [x] Clonar template pra `purchasing-service`
  *(feito em 2026-09-24 — `cp -r` + módulo renomeado via `sed` em todos os `.go`, proto/pb de exemplo removidos, build/vet limpos. Achado no caminho: o `sed` do módulo (`mtv-erp/service-template` → `mtv-erp/purchasing-service`) não pega strings soltas sem o prefixo `mtv-erp/` — sobraram duas em `main.go` (`InitTracer(ctx, "service-template")` e o `slog.Info` de startup) que não são erro de compilação, só ficariam com o nome errado no Jaeger/logs. Corrigido na mão. Vale conferir isso da próxima vez que clonar o template também)*
- [x] Modelar entidade `Purchase` (cabeçalho da compra — `id`, `supplier_id` (ref lógica pro `Supplier` do catalog-service), `invoice_number`, `invoice_date`, `invoice_value`)
- [x] Modelar entidade `PurchaseItem` (linha da compra — `id`, `purchase_id` (FK física, mesmo banco), `product_id`/`unit_id` (ref lógica pro catalog-service), `safra`, `quantity`), FK física `purchase_id → purchases(id)`
  *(feito em 2026-09-24 — `internal/db/models.go`. Achado no caminho: faltava `safra` (obrigatório no `Lot` do inventory-service, por item já que cada item pode vir de colheita diferente) — adicionado depois, sem migration nova já que nada tinha sido deployado ainda)*
- [x] Constraint de unicidade `(supplier_id, invoice_number)` — RF-PUR-1/RN6, bloqueia lançar a mesma nota fiscal duas vezes
  *(feito em 2026-09-24 — `UNIQUE (supplier_id, invoice_number)` na migration `000001_create_purchases_table`. ~~Ainda não mapeado pra `codes.AlreadyExists`~~ — mapeado em 2026-10-21, ver item das rotas do gateway)*
- [x] Escrever proto `purchasing.proto` (RPC: `CreatePurchase`, recebendo fornecedor + nota fiscal + lista de itens de uma vez)
  *(feito em 2026-09-24 — `PurchaseItemInput` (entrada) separado de `PurchaseItem` (completo, com `id`/`lot_id`), mesmo princípio do `CreateProductRequest` vs `Product`. Resposta inclui o `lot_id` de cada item, decisão explícita do usuário pra já vir com rastreabilidade sem precisar consultar o inventory de novo)*
- [x] Migrations + modelos GORM (purchases, purchase_items)
- [x] Implementar lógica de lançamento: `CreatePurchase` grava `Purchase` + `PurchaseItem`s, converte cada item pra kg (RN4 — chama `ConvertToKg` do catalog-service) e chama (via gRPC síncrono, por enquanto) o inventory-service `CreateLot` **uma vez por item**, antes de confirmar a compra
  *(feito em 2026-09-24/25 — primeira vez que um serviço do projeto vira **cliente** gRPC de outro (até então só servidor). Como `internal/pb` é `internal/` (Go bloqueia import entre módulos diferentes), `catalog.proto`/`inventory.proto` foram **copiados** (vendorizados) pra dentro do próprio `purchasing-service/proto/`, com `go_package` ajustado — sem workspace buf compartilhado no projeto, é o jeito pragmático dado o tamanho atual. `grpc.NewClient` com `insecure.NewCredentials()` (sem TLS entre serviços, igual todo o resto do projeto). Arquitetura em camadas por decisão explícita do usuário (preferência registrada em memória): `grpcserver` (só traduz proto↔Go) → `service/purchase_service.go` (regra de negócio: valida fornecedor via `GetSupplier`, valida produto via `GetProduct`, converte unidade via `ConvertToKg`, salva via `PurchaseRepository.Create` numa transação, cria 1 lote por item via `CreateLot`) → `db`/clients gRPC. Primeira transação (`db.Transaction`) do projeto — `Purchase`+`PurchaseItem`s só confirmam juntos)*
- [x] Testes unitários e de integração do fluxo compra lançada → lote(s) criado(s) no inventory (cobrir caso de múltiplos itens numa mesma compra)
  *(feito em 2026-09-28 — `internal/service/purchasing_test.go`. Decisão: Postgres real (testcontainers) só pro banco do purchasing, mas catalog-service/inventory-service **mockados** com `testify/mock` (não subir os 3 serviços de verdade pra testar) — troca consciente entre fidelidade e complexidade, primeira vez que o projeto usa mock em vez de integração real de ponta a ponta. `fakeCatalogClient`/`fakeInventoryClient` embutem a interface real (`catalogv1.CatalogServiceClient`) sem implementação + sobrescrevem só os métodos usados, pra não precisar implementar os 12+4 métodos inteiros. Achado no caminho: usei IDs tipo `"supplier-1"` no teste inicialmente — quebrou, porque as colunas são `UUID` de verdade no Postgres, corrigido com `uuid.NewString()`. Cobre: caminho feliz (2 itens, lote criado com `lot_id` certo) e fornecedor inexistente (`codes.NotFound` propagado via `%w` através do service)*
- [x] Deploy no k8s + validação de métricas/traces
  *(feito em 2026-09-28 — `deploy/purchasing-db/` e `deploy/purchasing-service/` copiados de `catalog-db`/`catalog-service` via `cp`+`sed`, NodePort de métricas `30083`. ConfigMap ganhou `CATALOG_SERVICE_ADDR`/`INVENTORY_SERVICE_ADDR` (nome curto do Service + porta, resolve por DNS interno do cluster, mesmo namespace) — primeira vez que um ConfigMap do projeto aponta pra outro serviço, não só infra externa. Deploy aplicado com arquivos nomeados (não a pasta inteira), já aprendendo com o incidente do inventory. **Validação end-to-end real** (não só o teste mockado): `CreatePurchase` via grpcurl contra o pod real — fornecedor + "Arroz parboilizado tipo 1" + "fardo 30kg" × 10 → devolveu `lotId` preenchido; conferido no inventory-service via `GetLotDetails` que o lote nasceu com `quantityKg: "300"` (10×30, conversão certa) e `purchaseItemId` apontando pro item certo. Prova que a cadeia purchasing→catalog→inventory funciona de verdade em produção, cobrindo o que o teste mockado não provava)*

---

## 🌐 Fase 5 — API Gateway + Frontend

### api-gateway (BFF REST)
*(planejamento alinhado em 2026-09-23 com a checklist da disciplina — Aulas 1 e 2, APIs REST em Go. A arquitetura em camadas `handler→service→repository` da aula não se aplica 1:1 aqui: pelo ADR-0001 o gateway não tem lógica de negócio nem banco próprio, então vira `handler REST → client gRPC` direto, sem camada de service/repository — divergência intencional, não omissão.)*
*(conferido em 2026-09-29 contra `escola-api` — projeto de referência que o professor disponibilizou no Moodle pra essa entrega. Confirma a estrutura em camadas acima (`cmd/server/main.go` → `internal/handlers/` → `internal/repositories/` (pra nós: clients gRPC) → `internal/models/` (DTOs) → `internal/json/` (WriteJSON/WriteError/DecodeJSON/ParseID)). 3 divergências decididas explicitamente: (1) `/api/v1` — o exemplo dele não versiona, mas ele recomendou como boa prática e disse que é opcional; decidimos manter; (2) `PUT` vs `PATCH` — o exemplo dele usa `PUT` (substituição completa) pra update, mas decidimos `PATCH` (bate com a checklist geral da disciplina E com o que realmente vamos expor — quase todo "update" nosso é `Deactivate*`, que é parcial por natureza); (3) nomes de campo JSON em inglês (`name`/`active`), não português como o exemplo dele — escolha do usuário, mantido consistente daqui pra frente)*
- [x] Clonar template pra `api-gateway`, mas reescrever o essencial: trocar `grpc.NewServer` por um servidor `net/http` com `go-chi/chi/v5` como router — recomendação da disciplina, 100% compatível com `http.Handler`. `internal/grpcserver/`, `internal/db/` e `internal/interceptors/` do template removidos (gateway não tem banco próprio nem servidor gRPC; middlewares do chi substituem os interceptors gRPC)
  *(feito em 2026-09-29/30 — decisão explícita: gateway usa **uma porta só** pra `/healthz`/`/readyz`/`/metrics`/`/api/v1/...`, diferente dos outros serviços que separam porta HTTP (infra) de porta gRPC (domínio) — aqui tudo já é HTTP, não faz sentido separar)*
- [x] Adicionar `github.com/go-chi/chi/v5` ao `go.mod`; montar `chi.NewRouter()` na raiz com middlewares globais via `r.Use`: `middleware.Logger`, `middleware.Recoverer`, `middleware.RequestID`, `middleware.Timeout`, `middleware.AllowContentType`
- [x] Versionar a API com `r.Route("/api/v1", ...)` — mantido por decisão explícita apesar do exemplo do professor não versionar (ver nota acima)
- [x] Definir rotas REST do gateway mapeando pros RPCs dos 4 serviços (auth, catalog, inventory, purchasing) — **concluído em 2026-10-21, feito uma de cada vez** (fatia vertical fina, não tudo de uma vez, decisão explícita dado o prazo): `GET /api/v1/products`, `GET /api/v1/products/{id}`, `POST /api/v1/products`, `PATCH /api/v1/products/{id}` e as 4 equivalentes de `/suppliers` feitos. `POST` valida corpo em duas camadas (checklist: `400` JSON malformado via `DecodeJSON`, `422` regra de negócio via `validateProductInput` — nome vazio), confirmado em produção: criação real (`201`), nome vazio (`422`), JSON quebrado (`400`). Estoque fechou a lista (auth feito em 2026-10-16, ver item do middleware abaixo)
  *(estoque feito em 2026-10-21 — `GET /api/v1/products/{id}/stock` (sub-recurso do produto, mas quem responde é o inventory: o cliente não sabe que produto e estoque moram em serviços diferentes) e `GET /api/v1/lots/{id}` (rastreabilidade, RF-INV-5). Gateway agora tem client pros 4 serviços, mas só **lê** do inventory — não há rota pra criar lote solto, então "todo lote nasce de uma compra" é garantido pela ausência da rota. DTOs com struct embutida (`LotStock{Lot; BalanceKg}`) achatam o JSON; `quantityKg` (o que entrou, imutável) × `balanceKg` (o que sobra). Produto sem lote → `200` com `totalKg: "0"` e `lots: []`, não 404. **Achado grave no caminho:** `CreateLot` gravava só o lote, sem a movimentação de entrada — saldo é soma das movimentações, então **todo lote nascido de compra tinha saldo 0** (o de 2026-09-28 ficou um mês assim). Passou despercebido porque o teste registrava a entrada na mão. Corrigido no inventory: `LotRepository.CreateWithEntry` grava lote + entrada numa transação (mesmo banco, dá pra ser atômico — ao contrário de compra × lote); `Create` e `ListByProduct` antigos removidos pra não sobrar caminho errado; migration de dados `000003_backfill_lot_entries` (`INSERT ... SELECT ... WHERE NOT EXISTS`, origem marcada `compra (migracao 000003)` pra o `down` desfazer só o que ela criou) aplicada em produção via port-forward + `DATABASE_URL` tirado do Secret sem passar pela tela. `GetStockByProduct` ganhou `repeated LotStock lots = 2` (campo novo com número novo — compatível, cópia antiga do proto no purchasing não precisou mudar) e virou 1 consulta (`LEFT JOIN` + `GROUP BY` + `COALESCE(SUM)`) no lugar do N+1. Todos os RPCs ganharam `validateID`, `NotFound` × `Internal` e validações (lote > 0, movimentação ≠ 0 porque o sinal tem significado). Testes renomeados pra inglês (`TestRegisterMovement_LotNotFound`) e o de saldo reescrito **sem** registrar a entrada na mão. Validado em produção: estoque 700 (3 lotes antigos corrigidos), compra nova de 8 sacos × 25kg → lote com entrada `compra` de 200kg, total foi pra 900, `404` lote inexistente)*
  *(compras feitas em 2026-10-21 — `POST /api/v1/purchases`, primeiro corpo com **lista aninhada** (`items: [...]`), protegido. Gateway fala só com o purchasing (client novo, `PURCHASING_SERVICE_ADDR`), que orquestra catalog + inventory por dentro. JSON em inglês (`harvest` ↔ `safra` do proto, ponte no handler); valor e data como string. Gateway valida só presença, com índice do JSON (`items[1]: o campo 'quantity' é obrigatório`, map + lista ordenada de nomes porque map não tem ordem). No purchasing-service: `validatePurchaseInput` na camada **service** (nota, valor > 0, ≥ 1 item, safra e quantidade > 0 por item, com "item N" contando de 1) antes de qualquer chamada de rede; `translateCatalogError` abre o erro com `status.Convert` (o `fmt.Errorf("%w")` antigo preservava o código mas vazava `rpc error: code = ... desc =` na mensagem) e traduz `NotFound`→`FailedPrecondition` (**422**, decisão do usuário: referência inexistente num POST não é "rota não existe"), `InvalidArgument` repassa, `Unavailable`/`DeadlineExceeded` repassa, resto `Internal`; nota duplicada via `TranslateError` + `ErrDuplicatedKey` → `AlreadyExists` (**409**, dívida de 2026-09-24 fechada). Testes: `TestValidatePurchaseInput` (padrão "mutate": base válida + uma alteração por caso), `TestCreatePurchase_NonExistentProduct` (repo `nil` de propósito, `.Once()` no mock pra item 1 ok / item 2 NotFound, confere a mensagem exata), nota duplicada no teste de sucesso. Validado em produção: `201` com 2 itens e `lotId` em cada (métricas confirmam 2× `CreateLot OK`), `409`, `422` item 2, `422` sem itens (barrado no gateway, nem aparece nas métricas do purchasing), `400` valor zero)*
  *(unidades feitas em 2026-10-20 — `GET/POST /api/v1/units` e `GET /api/v1/units/{id}/conversion?quantity=10` (primeira query string do projeto: GET não tem corpo; parâmetro ausente → `400`), protegidas pelo `RequireAuth`. Sem `GET/PATCH /units/{id}` de propósito — unidade é imutável (RF-CAT-6/RN2). Fator trafega como **string** no JSON (`conversionFactorKg`, primeiro campo camelCase multi-palavra) pra não passar por `float64`. Gateway só confere presença dos campos; regras numéricas ficam no catalog, que é o dono do dado: `validateFactor` (> 0, no máximo 4 casas via `f.Equal(f.Round(4))` — Postgres arredondaria em silêncio no `NUMERIC(12,4)` um fator que é travado pra sempre —, e < 100.000.000, limite da coluna) + `InvalidArgument`. `ConvertToKg`/`ConvertFromKg` ganharam `validateID` (pendência do ID mal formado) e helpers `parsePositiveDecimal` e `findUnit` (`NotFound` × `Internal`) — protege também o purchasing, que chama `ConvertToKg` por item. Teste de unidade puro `TestValidateFactor` (bordas: `25.10000` passa, `99999999.9999` passa, `100000000` falha) + casos no teste de integração (incluindo volta 75kg → 2,5 fardos). Validado em produção: `200` lista (fator sai `"30"`, sem zeros à direita — `decimal.String()` normaliza), `200` conversão 10 fardos = 300kg, `400` sem quantidade, `400` negativa, `400` 5 casas, `201` criar, `404` unidade inexistente)*
  *(`PATCH /products/{id}` feito em 2026-10-07 — corpo `{"active": false}`, responde `200` com o produto atualizado (chama `DeactivateProduct` + `GetProduct`, 2 RPCs). DTO `ProductPatchInput` usa `Active *bool`, não `bool` — com `bool` puro, corpo `{}` viraria `false` (zero value) e desativaria sem querer; ponteiro distingue "ausente" (`nil`, → `422`) de "false". `active: true` → `422`, não existe RPC de reativar. Achado no caminho: `catalog.DeactivateProduct` respondia sucesso pra ID inexistente — `UPDATE` que casa 0 linhas não é erro no Postgres. Corrigido no repository checando `RowsAffected == 0` → `gorm.ErrRecordNotFound`, traduzido pra `codes.NotFound` no grpcserver via `errors.Is`, com teste de integração. Validado em produção via `curl` contra o pod real: `200`, `404` (UUID inexistente, mensagem do catalog), `422` (`active: true`), `400` (JSON quebrado). `DeactivateSupplier` tem o mesmo bug, fica pra quando a rota de fornecedor for escrita)*
  *(rotas de `/suppliers` feitas em 2026-10-08 — `GET /`, `POST /`, `GET /{id}`, `PATCH /{id}`, mesmo molde dos produtos, em `handlers_suppliers.go` próprio. `document` validado só como não-vazio (decisão explícita — sem conferir CPF/CNPJ, coerente com o modelo simplificado). Novidade: helper `toSupplierDTO` (proto→DTO) em vez de repetir a montagem dos 5 campos em cada handler. `DeactivateSupplier` do catalog corrigido antes (mesmo bug do `RowsAffected == 0`), com teste. Validado em produção via `curl`: `201`, `422` (campo faltando), `200` (listar/buscar/desativar), `404` (UUID inexistente), `422` (`active: true`). **Achado:** ID com formato inválido (ex: `abc`) devolve `500` em todas as rotas `{id}` — o Postgres rejeita a sintaxe de UUID antes de procurar, vira erro de banco cru. Deveria ser `400`)*
  *(ID mal formado resolvido em 2026-10-09 — barrado **nos dois lados**: (1) gateway: `json.ParseID` devolve `(string, error)` conferindo com `uuid.Parse`, as 4 rotas `{id}` respondem `400` sem chamar o catalog; (2) catalog-service: helper `validateID` no topo de `GetProduct`/`DeactivateProduct`/`GetSupplier`/`DeactivateSupplier` devolve `codes.InvalidArgument`, protegendo quem chama direto via gRPC (purchasing, grpcurl). Bônus: `GetProduct`/`GetSupplier` deixaram de responder `NotFound` pra ID mal formado. Achado no caminho: o `validateID` foi colado primeiro **depois** da chamada ao repository — compilava, mas nunca fazia efeito (erro de ordem lógica, não de sintaxe); teste novo com `"abc"` nos 4 RPCs protege contra isso. `ConvertToKg`/`ConvertFromKg` (`unit_id`) ficam pra quando as rotas de unidades forem escritas. Validado em produção: `400` em GET/PATCH com `abc`, `404` mantido pra UUID válido inexistente)*
  *(2026-10-13 — fechando os critérios do professor pra apresentação de 2026-10-15 (demo ao vivo, sem slides). `GET /api/v1/addresses/{cep}` via ViaCEP, primeira chamada a API REST **externa** do projeto: client em `internal/clients/viacep/` com `context.WithTimeout` próprio (5s), `defer resp.Body.Close()`, confere `StatusCode`, e erros sentinela (`ErrInvalidCEP`/`ErrNotFound` = negócio → `400`/`404`; `ErrTimeout`/`ErrUnavailable` = infra → `504`/`502`, logados). Achado: ViaCEP responde **`200` com `{"erro":"true"}`** pra CEP inexistente — conferir só o status não basta, detectado pelo campo `cep` vazio. Handler recebe interface `AddressLookup` (lado de quem usa), pra testar com fake. `VIACEP_BASE_URL` no ConfigMap. Junto: `WriteGRPCError` mapeia `Unavailable`→`503` e `DeadlineExceeded`→`504`; `HandleListProducts` parou de escrever `500` fixo; `migrations/` (sobra do template) removida do gateway; catalog `GetProduct`/`GetSupplier` só devolvem `NotFound` pra `ErrRecordNotFound`, resto vira `Internal`. Achado no deploy: `docker build` rodado de dentro de `catalog-service/` empacotou o catalog com a tag do gateway → pod novo em `CrashLoopBackOff` (`DATABASE_URL não pode ser vazio`), mas o pod antigo seguiu atendendo — rolling update só mata o velho quando o novo fica pronto. Validado em produção: `200`, `400`, `404`)*
  📚 Estudar: tradução verbo-RPC → substantivo-REST — RPCs como `CreateProduct`/`ListProducts`/`DeactivateProduct` não viram rota 1:1 por nome; ex: `DeactivateProduct` vira `PATCH /products/{id}`, não uma rota própria
- [x] Implementar tradução REST → gRPC (handlers HTTP chamando clients gRPC internos direto, sem camada de service/repository intermediária) — padrão confirmado pelo `escola-api` (handler → store direto, sem camada extra)
  *(proto do catalog-service vendorizado em `api-gateway/proto/catalog/v1/`, mesmo processo do purchasing-service)*
- [x] **Pré-requisito, adiantado da Fase 7 (2026-09-23):** *(concluído em 2026-10-21 — feito incrementalmente junto de cada rota, como planejado; todos os RPCs dos 4 serviços agora devolvem código gRPC certo e separam negócio de infra)* revisar auth/catalog/inventory/purchasing e garantir que cada erro de negócio devolve `status.Error(codes.X, ...)` com o código certo — feito parcialmente (`catalog.GetProduct`/`GetSupplier`/`DeactivateProduct`, `inventory.RegisterMovement`/`GetLotDetails`), falta o resto de cada serviço. Vamos resolver incrementalmente: só arruma o RPC de origem quando a rota do gateway que depende dele for escrita, não tudo de uma vez adiantado
- [x] Implementar tradução de status gRPC → HTTP com helper padronizado: `NotFound`→404, `InvalidArgument`→400, `AlreadyExists`→409, `FailedPrecondition`→422, erro inesperado→500 sempre logado (sem vazar a mensagem interna real pro cliente nesse último caso)
  *(feito em 2026-10-01 — `internal/json/grpcerror.go`, `WriteGRPCError(w, err)`: usa `status.Convert(err)` + `switch st.Code()`. Nos casos esperados, repassa `st.Message()` (a mensagem que o serviço de origem já escreveu, ex: `produto "xyz" não encontrado`) em vez de reescrever uma nova. Validado via `GET /products/{id}` com UUID inexistente: 404 com a mensagem exata do catalog-service)*
- [x] Definir DTOs REST próprios (structs com `json:"campo"`) em vez de serializar direto as structs geradas do protobuf; listas vazias retornam `[]` (`make([]T, 0, n)`), nunca `null`
  *(`internal/models/models.go` — `Product{ID, Name, Active}`, campos em inglês por decisão do usuário)*
- [x] Implementar middleware de autenticação no gateway (valida JWT via chamada ao auth-service), no formato `func(http.Handler) http.Handler`, registrado só nas rotas que exigem login (não no router raiz)
  *(feito em 2026-10-16 — `internal/auth/middleware.go`: `RequireAuth(authClient)` lê `Authorization: Bearer`, chama `ValidateToken` do auth-service (gateway não conhece o segredo JWT, RF-AUTH-3) e guarda `User{ID, Role}` no context com chave de tipo privado (`contextKey struct{}`); `RequireRole("admin")` lê esse usuário e devolve `403` se o papel não bate, `401` se não houver usuário (nega por padrão se montado sem o `RequireAuth`). Montagem: `r.Group` + `r.Use(RequireAuth)` envolve todo o `/api/v1` menos `POST /auth/login`; `r.With(RequireRole("admin"))` só no `POST /users`. Auth-service fora do ar no middleware vira `503`, não `401`. Rotas novas: `POST /api/v1/auth/login` (`200` + token; `Unauthenticated`→`401` adicionado no `WriteGRPCError`) e `POST /api/v1/users` (`201`, sem senha na resposta; `409` e-mail repetido). Proto do auth vendorizado em `api-gateway/proto/auth/v1/`, `AUTH_SERVICE_ADDR` obrigatório no config + ConfigMap. No auth-service: `Login` devolve `Unauthenticated` com mensagem idêntica pra e-mail inexistente e senha errada (RF-AUTH-2/RN1, evita enumeração) e `Internal` pra erro de banco; `CreateUser` valida papel (`InvalidArgument`) e detecta e-mail repetido via `gorm.Config{TranslateError: true}` + `gorm.ErrDuplicatedKey` (`AlreadyExists`). Testes: `middleware_test.go` com fake do auth (header ausente/mal formado barra sem chamar o auth, `503` com auth fora, admin `200` / operador `403`) + casos novos no `login_test.go`. Primeiro admin criado direto via `grpcurl` no auth-service (porta dos fundos intencional, só acessível de dentro do cluster). Validado em produção via `curl`: `401` sem token, `401` senha errada, `200` login, `200` com token, `201` criar operador, `409` repetido, `403` operador em `/users`, `401` token falso)*
- [x] Gerar documentação OpenAPI/Swagger das rotas do gateway
  *(feito em 2026-10-23 — swaggo (decisão do usuário: anotações `// @...` colado em cima de cada handler, em vez de `openapi.yaml` à mão), 17 operações em 8 tags, DTOs de `models.go` viram schemas sozinhos, `@securityDefinitions.apikey BearerAuth` gera o botão Authorize e só `/auth/login` fica sem `@Security` (espelho do router). Servido em `/swagger/*` (público, fora do `r.Group` — ler a doc é livre, usar as rotas exige token) com `http-swagger/v2` + import `_ "mtv-erp/api-gateway/docs"` (registra a spec por efeito colateral). Pegadinhas: (1) `http-swagger` puxa `swag` v1.8.1, mas o CLI v1.16.4 gera campos que ela não tem (`unknown field LeftDelim`) — fixar `github.com/swaggo/swag@v1.16.4` igual ao CLI; (2) linha em branco entre o bloco de anotações e o `func` faz o swag ignorar a rota (regra do godoc: comentário só pertence à função se estiver colado); (3) `docs/` é gerado e **commitado** (Dockerfile não roda `swag init`) — alvo `make swagger` adicionado pra não esquecer de regenerar. Gera Swagger 2.0, não OpenAPI 3. Validado em produção: login → Authorize → estoque pelo navegador)*
- [x] Deploy do gateway no k8s — validado com `/products`; Ingress feito em 2026-10-27
  *(Ingress em `deploy/api-gateway/ingress.yaml`, host `api.192.168.1.44.nip.io` (decisão do usuário: nip.io em vez de `/etc/hosts`, funciona em qualquer máquina da rede). Cuidado central: o Ingress do sistema de produção `comprassularroz` não tem host e pega tudo na porta 80 — o nosso **precisa** de `host:` próprio; Traefik prioriza a regra mais específica. Aplicado com `--dry-run=server` antes e teste antes/depois no sistema da empresa (`200 781` idêntico). Achado: antes do apply, o nosso nome já respondia 200 — mas era o frontend deles respondendo tudo; quem provou a diferença foi o corpo (`ok` do healthcheck), não o status. Runbook atualizado em `docs/deploy.md`. Sem HTTPS ainda)*
- [x] CORS no gateway *(adicionado em 2026-10-27, pré-requisito do frontend — `github.com/go-chi/cors` v1.2.2 no router raiz, depois das métricas e **antes** do `r.Group` protegido: o preflight `OPTIONS` não leva token, então precisa ser respondido antes do `RequireAuth` (testado em rascunho: preflight dá 200, e até o 401 leva `Access-Control-Allow-Origin`, o que deixa o frontend ler "token expirado"). Origens via `CORS_ALLOWED_ORIGINS` (lista separada por vírgula, `splitCSV` com teste em tabela), padrão `http://localhost:3000` (Nuxt local); nunca `*`. Métodos só os que a API usa (GET/POST/PATCH/OPTIONS), headers `Authorization` + `Content-Type`, `MaxAge` 300s, sem `AllowCredentials` (token vai em header, não cookie). Validado via Ingress imitando o navegador: origem permitida recebe `Access-Control-Allow-Origin`, origem estranha não — e o servidor responde 200 nos dois: quem bloqueia é o navegador, CORS não é firewall)*
  *(feito em 2026-09-30 — `deploy/api-gateway/` copiado do purchasing-service, bem enxugado: sem `secret.yaml` (gateway não tem banco), Deployment/Service com **uma porta só** (`http`, sem `grpc`). NodePort de métricas `30084`. Achado no caminho: `service-metrics.yaml` acabou ficando com o mesmo conteúdo do `service.yaml` (mesmo `name: api-gateway`, sem NodePort) — o `kubectl apply` da pasta viu os dois arquivos definindo "o mesmo" recurso e só criou um, faltando o Service de métricas. Corrigido restaurando o `name: api-gateway-metrics` + `type: NodePort`. `GET /api/v1/products` confirmado via `curl` contra o pod real: 200, JSON com os 5 produtos do catalog-service, campos em inglês certos. Falta o Ingress (só dá pra acessar via port-forward por enquanto, não tem URL externa de verdade ainda) — Fase 8 do TODO já previa isso)*

### Fundação do frontend
- [x] Decidir entre PrimeVue e Naive UI (avaliar componentes de tabela/formulário disponíveis, tamanho do bundle)
  *(decidido em 2026-10-27: PrimeVue, pelo conjunto mais completo pra formulário de negócio e `DataTable`. **Achado em 2026-10-28:** PrimeVue **5.0.0+ (2026-07-15) deixou de ser MIT** — virou "PrimeUI License" comercial com chave (sem ela, faixa vermelha "Invalid PrimeUI license" na tela, e os termos proíbem esconder). Tier gratuito só pra organizações < US$1M/ano, < 10 funcionários, < 5 devs — depende da MTV, não do estudante. Decisão: fixar a **4.5.5 (MIT)** com `--save-exact` (`primevue@4.5.5`, `@primevue/nuxt-module@4.5.5`, `@primeuix/themes@2.0.3`), mesma API e tema Aura, testado com Nuxt 4. Lição: conferir licença de dependência antes de instalar — o build não quebra quando a licença muda)*
- [x] Criar projeto Nuxt ~~3~~ **4** (`frontend/`)
  *(feito em 2026-10-27 — Nuxt 4.6 (a 3 virou versão de saída), template `minimal`, código em `app/`. Pegadinha: o `create nuxt` cria um `.git` dentro de `frontend/` mesmo com `--gitInit false` — repositório dentro de repositório; responder "No" e conferir com `ls -a frontend`)*
- [x] Configurar Tailwind CSS no projeto
  *(Tailwind 4 via `@tailwindcss/vite` — o módulo `@nuxtjs/tailwindcss` que os tutoriais citam ainda é Tailwind 3)*
- [x] Configurar Pinia (store de auth com token JWT)
  *(feito em 2026-10-28 — `pinia@4.1.0` + `@pinia/nuxt@1.0.3` fixos. Decisão: **SPA** (`ssr: false`) — ERP interno atrás de login não precisa de SEO, e o token no `localStorage` só existe no navegador; deploy vira arquivos estáticos, sem servidor Node no cluster. `stores/auth.ts` (token em memória + `localStorage`, `isLoggedIn` com `computed`), `middleware/auth.global.ts` (sem token → `/login`; com token no `/login` → `/`) — é conforto, não segurança: quem protege é o `RequireAuth` do gateway. `composables/useApi.ts`: `$fetch.create` com `baseURL` do `runtimeConfig.public.apiBase` (sobrescrevível por `NUXT_PUBLIC_API_BASE`), `onRequest` põe o `Authorization: Bearer`, `onResponseError` com 401 (token expirado) faz logout + vai pro login. O login usa `$fetch` puro de propósito: lá 401 é "senha errada", não "sessão expirada")*
- [-] ~~Configurar TanStack Query pra Vue (client de dados apontando pro api-gateway)~~
  *(riscado do MVP em 2026-11-18 — o app não tem o problema que ele resolve: cada tela busca o que precisa no `onMounted`/`watch`, sem lentidão nem buscas repetidas que incomodem. Uma dependência a menos; volta à mesa se aparecer cache/sincronização entre telas como dor real)*
- [x] Configurar VeeValidate + Zod (schema de validação de formulário compartilhado)
  *(feito em 2026-11-03 junto com a tela de compra — ver abaixo)*
  📚 Estudar: VeeValidate + Zod — como conectar schema Zod ao form do VeeValidate pra validação tipada

### Telas mínimas do MVP
- [x] Tela de login (consome auth-service via gateway)
  *(feita em 2026-10-28 — `pages/login.vue`, PrimeVue `InputText`/`Password`/`Button`/`Message`, erro lido sempre de `e.data.error` (o formato `{"error": ...}` padronizado do gateway se pagando), fallback pra quando nem houve resposta (gateway fora ou CORS). Validado no navegador: preflight `OPTIONS` + `POST` na primeira tentativa, só `POST` na segunda — `Access-Control-Max-Age: 300` funcionando)*
- [x] Tela de listagem/cadastro de produtos e unidades de medida (catalog)
  *(unidades feitas em 2026-11-12 — `pages/units/index.vue`, cadastro em `Dialog` já com VeeValidate + zod (`resetForm()` ao abrir, porque o formulário vive na página e fechar o Dialog só esconde); erro de formato embaixo do campo (zod, requisição nem sai) × erro do backend dentro do Dialog (nome repetido). Regras `requiredText`/`positiveDecimal` movidas pra `schemas/rules.ts` e reaproveitadas pela compra e pela unidade; `unitSchema` espelha o `validateFactor` do catalog (> 0, até 4 casas, < 100.000.000). Coluna "1 Saco 50 kg = 50 kg" com `formatKg`. Sem botão de desativar: a API de unidades não tem essa rota)*
  *(listagem de produtos feita em 2026-10-30 — `pages/products/index.vue` com `DataTable` (ordenação por coluna sem código), `Tag` na coluna "Ativo" via template `#body`. Testado: header `Authorization` presente na requisição; token adulterado no `localStorage` → 401 → volta pro login sozinho. Falta: cadastro e desativação de produto, tela de unidades)*
  *(2026-10-30 — layout `layouts/default.vue` com menu lateral (`v-for` + `NuxtLink active-class`), `<slot />` pra página, papel do usuário **lido** (não validado) do payload do JWT só pra exibir; login com `definePageMeta({ layout: false })`. Cadastro em `Dialog` modal (erro do gateway aparece dentro da janela, que continua aberta) e o produto criado (resposta 201 com o objeto) entra na lista com `push`, sem recarregar; desativação com `ConfirmDialog` explicando a consequência e `filter` tirando da lista; `Toast` e `ConfirmDialog` montados uma vez no layout (o módulo do PrimeVue registra os serviços sozinho). `primeicons@7.0.0` (MIT) pros ícones. Falta: tela de unidades)*
- [x] Tela de consulta de estoque por produto/lote, incluindo rastreabilidade (inventory)
  *(feita em 2026-10-30 — `pages/stock/index.vue`: `Select` com `filter` escolhe o produto e um `watch` busca `/products/{id}/stock` (watch = ação quando um valor muda; computed = valor derivado); `DataTable` com entrada × saldo e `#empty`; clique na linha abre um `Drawer` com `GET /lots/{id}` e as movimentações (`Tag` colorida por tipo, origem visível — RF-INV-5). `utils/format.ts` com `formatKg` (`Intl.NumberFormat('pt-BR')`, só pra exibir — conta nunca no front) e `formatDate` cortando a string, sem `new Date()`, pra evitar o bug de fuso (data sem hora = meia-noite UTC = dia anterior no Brasil))*
- [x] Tela de lançamento de compra — passo único (purchasing, ver RF-PUR-1)
  *(feita em 2026-11-03 — `pages/purchases/new.vue` com VeeValidate 4.15.1 + `@vee-validate/zod` 4.15.1 + **zod 3.25.76** (o adaptador só aceita zod 3; tudo MIT, `--save-exact`). Schema em `schemas/purchase.ts` espelhando o backend: `transform` vírgula→ponto (o valor validado vai direto no body, decimais seguem como texto), `refine` pra > 0 e casas decimais, `z.infer` gerando o tipo. `useFieldArray` pros itens (`emptyItem()` como função pra não compartilhar objeto; `:key="item.key"`, não o índice), erros de item só depois do 1º envio (`submitCount`). `Promise.all` carrega fornecedores/produtos/unidades em paralelo. PrimeVue forçado no tema claro (`darkModeSelector: '.app-dark'`) — seguia o modo escuro do sistema e deixava labels invisíveis. Regras novas de negócio, levadas também pro purchasing-service (`validatePurchaseInput`, regex compiladas uma vez no pacote, com testes): número da nota só dígitos (1–9, NF-e) e safra `MM/AAAA` com mês 01–12. Dado de teste ruim gravado antes da regra (nota `" "`, lote de 10000) ficou no banco)*
- [x] Deploy do frontend (build estático ou SSR no k8s, conforme decisão de infra)
  *(feito em 2026-11-12 — build estático (`nuxt generate`, SPA) servido por nginx: `frontend/Dockerfile` multi-stage (`node:24-alpine` com `npm ci --ignore-scripts` → `nginxinc/nginx-unprivileged:1.28-alpine`, não-root, porta 8080, só a `.output/public` na imagem final). `nginx.conf`: `try_files $uri $uri/index.html /index.html` (o generate pré-renderiza uma pasta por rota; com `$uri/` o nginx redirecionava pra pasta usando a própria porta 8080 → `absolute_redirect off` também), cache de 1 ano + `immutable` em `/_nuxt/` (nome com hash) e `no-cache` no `index.html`, `/healthz` pras probes (não baixar 600 KB a cada 10 s). `deploy/frontend/` com deployment, service e ingress em `app.192.168.1.44.nip.io` (host próprio, ritual de foto antes/depois do sistema da empresa). `CORS_ALLOWED_ORIGINS` do gateway com as duas origens. `apiBase` fica gravado no build — mudar o endereço da API = gerar a imagem de novo)*

---

## 🔄 Fase 6 — Mensageria e sagas

### Primeira comunicação assíncrona
*(evento renomeado em 2026-08-24 de `MercadoriaRecebida` pra `CompraLançada`, refletindo o lançamento em passo único — ver RF-PUR-1. Atualizado em 2026-08-27: mensageria trocada de NATS pra RabbitMQ, ver ADR-0009 — motivo de aprendizado/currículo, não técnico.)*
- [x] Definir schema do evento `CompraLançada` (payload: lote, produto, quantidade em kg, timestamp)
  📚 Estudar: versionamento de eventos em mensageria — como evoluir o schema de um evento sem quebrar consumidores antigos
  *(feito em 2026-11-18 — protobuf `PurchaseCreated` em `purchasing-service/proto/purchasing/v1/events.proto` (dono: purchasing, que publica), com cópia em `inventory-service/proto/purchasing/v1/` trocando só o `go_package`. **Um evento por compra** (não por item): `event_id` (chave de idempotência), `occurred_at` (`google.protobuf.Timestamp` — é um instante), `purchase_id`, `received_at` (string `AAAA-MM-DD` — é data de calendário, sem fuso; evita o bug de fuso visto no front) e `items[]` com `purchase_item_id`, `product_id`, `harvest`, `quantity_kg` (string, já em kg). Campo novo usa `harvest` em vez de `safra` (regra de identificadores em inglês; protos antigos ficam como estão). Versionamento: no protobuf o que viaja é o **número** do campo — acrescentar campo com número novo é seguro (leitor antigo ignora); reaproveitar número ou mudar tipo quebra em silêncio)*
- [x] Trocar a chamada síncrona gRPC de lançamento de compra (Fase 4) por publish do evento `CompraLançada` via RabbitMQ no purchasing-service
  *(concluído em 2026-11-24 — parte 6: `CreateLot` síncrono removido do `CreatePurchase`; purchasing não tem mais client nem contrato do inventory (`INVENTORY_SERVICE_ADDR` saiu da config, do ConfigMap e do compose; `proto/inventory` e `internal/pb/inventory` removidos). `lot_id` saiu do `PurchaseItem` (`reserved 6; reserved "lot_id"` nas duas cópias do proto); gateway responde `201` sem `lotId` (DTO + Swagger regenerado com a explicação da consistência eventual); toast do front: "Os lotes aparecem no estoque em instantes". O RPC `CreateLot` continua existindo no inventory (sem chamador), idempotente.)*
  *(decisões de 2026-11-18: **Transactional Outbox**, resposta `201` **sem `lotId`** (consistência eventual), formato protobuf. RabbitMQ virou StatefulSet com PVC (`deploy/rabbitmq/statefulset.yaml`) — testado: fila durável + mensagem persistente sobrevivem a `kubectl delete pod rabbitmq-0`. Parte 3 feita: migration `000003_create_outbox_table` (`id` = `event_id`, sem default; `event_type`; `payload BYTEA` com os bytes do protobuf; `published_at` NULL = pendente; índice parcial `WHERE published_at IS NULL`). Ids da compra e dos itens passaram a ser gerados no Go (`uuid.NewString()`) pra o evento poder ser montado **antes** do `INSERT`; `PurchaseRepository.Create` grava compra + itens + evento na **mesma transação** (resolve o dual-write). De quebra: corrigido o down da 000002 (`purchase_item` → `purchase_items`). O `CreateLot` síncrono continua por enquanto. 4a feita em 2026-11-19: `OutboxRepository` (`FetchUnpublished` ordenado por `created_at`, limite ≤ 0 → vazio; `MarkPublished` só marca se ainda `published_at IS NULL`); teste confirma que nota duplicada não gera evento e que o payload volta a ser um `PurchaseCreated` válido. QA (subagente `qa-tester`) adicionou `internal/db/outbox_test.go` e `internal/service/purchase_outbox_test.go` (atomicidade, rollback, ordem/limite, migrations up→down→up, multi-item) e achou o risco de lote duplo na transição → decidido `UNIQUE` em `lots.purchase_item_id` no inventory como chave de idempotência (ver ADR-0007 §5). 4b feita em 2026-11-19: `internal/messaging/publisher.go` com `amqp091-go` v1.17.0 (BSD-2-Clause) — exchange topic `purchasing.events`, mensagem persistente, publisher confirms e `mandatory=true` (sem fila ligada → `ErrUnroutable`, não marca publicado), reconexão automática, mutex. QA achou e foi corrigido: return antigo (de publicação que estourou timeout) vazava pra publicação seguinte → agora compara `MessageId` e descarta o canal após timeout; `Publish` após `Close` reabria conexão; `Dial` sem timeout (agora 5s). 15 testes com testcontainers RabbitMQ, `-race` limpo. 4c feita em 2026-11-19: `internal/relay` (loop a cada 2s, lotes de 100, esvazia lote cheio na hora, para no 1º erro pra manter ordem, só marca depois do confirm; log só na transição falha/normal), `RABBITMQ_URL` obrigatória, `main` com `signal.NotifyContext` + desligamento ordenado (GracefulStop, `http.Server.Shutdown`, espera o relay; tracer com prazo de 3s) e publisher "adiado" se o broker estiver fora na subida (serviço sobe mesmo assim). QA fez smoke test do binário real (Postgres + RabbitMQ em container): 253 eventos publicados, broker caindo/voltando, subida com broker fora, evento sem fila fica pendente, SIGTERM, e uma **duplicata real** reproduzida (broker pausado) — confirma a necessidade do consumidor idempotente. Corrigidos achados do QA: `conn.Close` sem prazo travava o desligamento (agora `CloseDeadline` 2s), dial ignorava o deadline do Publish, `BatchSize`/`Interval` ≤ 0 (laço infinito/pânico), `RABBITMQ_URL` só com espaços. Faltam: relay com publisher confirms (+ teste conferindo a outbox via `FetchUnpublished`), consumer idempotente no inventory, remover o `CreateLot` síncrono e ajustar gateway/front pro `201` sem `lotId`. ⚠️ Não deployar o purchasing antes de aplicar a migration 000003 no banco de produção — sem a tabela `outbox`, todo lançamento de compra falha)*
  *(motivação concreta, anotada em 2026-10-21: hoje o `CreatePurchase` grava a compra e **depois** chama `CreateLot` item a item — se o inventory cair no meio, a compra fica gravada com lotes faltando, sem rollback possível entre os dois bancos (transação distribuída). A mensagem de erro já avisa o ID da compra incompleta, mas a inconsistência continua. Evento durável + consumidor idempotente é o que resolve)*
  📚 Estudar: exchanges e filas no RabbitMQ (direct/topic/fanout) — qual tipo de exchange faz sentido pra esse evento
- [x] Implementar subscriber do evento no inventory-service (cria o lote a partir do evento recebido)
  *(feito em 2026-11-23 — `internal/messaging/consumer.go` (consumidor genérico: declara topologia — exchange `purchasing.events`, fila durável `inventory.purchase-created`, DLX `inventory.dlx` + DLQ `inventory.purchase-created.dlq` —, prefetch 10, ack manual só depois do commit, reconexão a cada 2s, métrica `inventory_messages_processed_total{queue,result}`) + `internal/events/purchase_created.go` (desserializa o protobuf, valida — UUIDs, data `AAAA-MM-DD`, itens, `purchase_item_id` repetido, kg > 0 — e cria todos os lotes da compra numa transação). Payload inválido → DLQ; erro de banco → volta pra fila após 2s. `RABBITMQ_URL` obrigatória; `main` com desligamento ordenado (SIGTERM).)*
- [x] Implementar idempotência no consumidor (mesmo evento processado duas vezes não duplica lote)
  *(feito em 2026-11-23 — migration `000004`: `UNIQUE (purchase_item_id)` em `lots`; inserção com `ON CONFLICT DO NOTHING` e entrada de estoque só para lote criado de verdade. Vale também pro `CreateLot` síncrono, que agora devolve o lote existente — ordem entre síncrono e evento na transição não importa. Ver ADR-0007 §5. QA (2026-11-23) — corrigidos: kg fora de `NUMERIC(12,4)` passava na validação (10^8 girava em requeue eterno; 0.00001 virava lote de 0 kg) → `db.ValidateQuantityKg` no consumidor, no `CreateLot` e no repositório, e o purchasing agora arredonda o kg convertido pra 4 casas e recusa acima do limite antes de gravar; pânico no handler derrubava o processo → `recover` vira erro permanente (DLQ); requeue sem limite → quorum queue com `x-delivery-limit` 150; fila com argumentos incompatíveis (PRECONDITION_FAILED) agora loga erro a cada tentativa; deadlock com itens em ordem invertida → inserção ordenada por `purchase_item_id`; lote existente com dados divergentes agora loga aviso. QA também fez ponta a ponta com bytes reais de `PurchaseCreated` (Postgres + RabbitMQ): idempotente, item inválido → DLQ sem lote parcial, item já criado pelo síncrono não duplica. ⚠️ Se algum dia houver `purchase_item_id` duplicado no banco, a migration 000004 falha e fica `dirty` (limpar dados + `migrate force 3`) — em 2026-11-19 produção tinha 8 lotes / 8 itens distintos.)*
  📚 Estudar: idempotência em consumidores de mensageria — chave de deduplicação, at-least-once delivery do RabbitMQ
- [x] Testar cenário de falha: inventory-service fora do ar durante publish — validar que a mensagem não se perde (fila durável + publisher confirms)
  *(feito em 2026-11-24 no compose local: inventory parado → `POST /purchases` `201`, fila `inventory.purchase-created` com 1 mensagem e 0 consumidores (o contador do RabbitMQ leva ~3s pra atualizar) → `docker compose start inventory-service` → lote criado sozinho, estoque 600 → 900 kg, sem duplicar. Roteiro bom pra demo.)*
  📚 Estudar: filas duráveis e publisher confirms do RabbitMQ — equivalente ao que JetStream resolveria no NATS
- [x] Documentar o fluxo assíncrono resultante num ADR-0007: "Lançamento de compra via evento assíncrono (RabbitMQ)"

### Observabilidade da mensageria
- [x] Propagar trace context através do evento RabbitMQ (correlacionar span do publish com o do consumo)
  *(feito em 2026-11-24 — outbox ganhou `request_id` e `traceparent` (migration purchasing 000004); o relay reconstrói o contexto e abre o span `publish purchase.created`; o publisher põe `traceparent` + `x-request-id` nos headers AMQP; o consumidor extrai e abre `consume inventory.purchase-created`. Junto: `otelhttp` na borda do gateway e `otelgrpc.NewClientHandler()` em todo client gRPC (antes nenhuma chamada de saída levava o traceparent — o gateway nem aparecia no Jaeger). Resultado: 1 trace com 13 spans do gateway ao inventory. Ver `docs/apresentacao-2.md` itens 8.2/8.4.)*
- [x] Adicionar métrica de mensagens processadas/falhas no inventory-service
  *(feito em 2026-11-23 junto com o consumidor — `inventory_messages_processed_total{queue,result}` com `result` = `ack` | `dead_letter` | `requeue`)*

---

## ✅ Fase 7 — Testes end-to-end e polimento

- [ ] Escrever teste E2E do fluxo completo: login → cadastro de produto → criação de pedido de compra → recebimento → evento assíncrono → lote criado → consulta de estoque
- [ ] Revisar mensagens de erro consistentes em todos os serviços (texto, não código — o código gRPC apropriado já foi adiantado pra Fase 5, é pré-requisito do gateway)
  📚 Estudar: gRPC status codes — quando usar `InvalidArgument` vs `FailedPrecondition` vs `NotFound`
- [~] Revisar logs estruturados de todos os serviços (padronizar campos: `service`, `trace_id`, `level`)
  *(2026-11-24 — todo log de chamada gRPC tem `request_id`, `trace_id`, `caller` (serviço que chamou), `method`, `code`, `duration_ms`, com nível ERROR para erro de infra; gateway trocou o `middleware.Logger` (texto) por slog JSON com rota-molde. Falta só o campo `service` fixo em cada log.)*
- [~] Criar dashboard Grafana consolidado do MVP (requests/s, latência, taxa de erro por serviço)
  *(api-gateway feito em 2026-10-19 — (1) `prometheus.yml` do servidor (`/home/admintiago/monitoring/prometheus/prometheus.yml`, fora do repo) ganhou os jobs `api-gateway` (`172.18.0.1:30084`) e `purchasing-service` (`:30083`), que tinham NodePort de métricas mas nunca eram coletados; reload via `docker kill --signal=HUP prometheus`. (2) `api-gateway/internal/metrics/http.go`: middleware no router raiz (pra contar inclusive os `401` do `RequireAuth`) com counter `http_requests_total{method,route,status}` e histograma `http_request_duration_seconds{method,route}`; label `route` usa o **molde** do chi (`RoutePattern()`, lido depois do `next`), nunca a URL real — evita explosão de cardinalidade com IDs; rota inexistente vira `"desconhecida"`. Achado: requisição barrada no middleware de auth tem molde `/api/v1/products` e a que chega no handler tem `/api/v1/products/` — mesma rota em 2 séries; normalizado com `TrimSuffix("/")`. Status capturado com `middleware.NewWrapResponseWriter` (o `ResponseWriter` padrão não expõe o status escrito). (3) Dashboard RED versionado em `deploy/monitoring/grafana-api-gateway.json` (import com `__inputs`/`${DS_PROMETHEUS}`): serviços no ar, req/s por rota, req/s por status (empilhado), taxa de erro, p95; filtra `route=~"/api/.*"` pra tirar probes do kubelet e scrape do Prometheus. Medido: p95 de `/addresses/{cep}` ~490ms (ViaCEP) vs ~9ms nas rotas do catalog. Falta: métricas de requisição nos serviços gRPC (interceptor), que hoje só expõem métricas do processo Go)*
  *(serviços gRPC feitos em 2026-10-19/20 — auth, catalog, inventory, purchasing e service-template com `go-grpc-middleware/providers/prometheus` v1.1.1 (decisão do usuário: biblioteca pronta em vez de interceptor próprio): `grpc_server_handled_total{grpc_method,grpc_code}` + histograma `grpc_server_handling_seconds`. Interceptor de métricas é o **primeiro** da chain (fica por fora do `Recovery`, senão panic passa direto sem ser contado). `InitializeMetrics` cria as séries zeradas pra todo método × código (204 séries no catalog sem tráfego: 12 RPCs × 17 códigos) — resolve o undercount de série nova. Achado: com os buckets padrão (primeiro em 5ms), todo RPC interno dava p95 = 4,75ms — artefato de interpolação (0,95 × 5ms) por tudo cair no primeiro bucket; buckets trocados por `0.0005…1`. Medido de verdade: `ValidateToken` 0,67ms, `ListProducts`/`GetProduct` ~2,4ms, gateway `/products` ~9,5ms → ~6ms é rede (2 idas e voltas) + gateway, não trabalho dos serviços. `ValidateToken` é o RPC mais chamado do sistema (1 por requisição protegida) — auth é ponto único de falha. Dashboard ganhou seção gRPC: chamadas/s por método, por código (empilhado), **taxa de erro de infra** (só `Internal|Unavailable|DeadlineExceeded|Unknown|DataLoss` — `NotFound` etc. são resposta de negócio, não falha) e p95 por método; janelas trocadas de `[1m]` pra `[5m]` (tráfego em rajada dava NaN). Pendente: template com os buckets novos (commit separado))*
- [~] Revisar e ajustar timeouts/retries nas chamadas gRPC entre serviços
  *(2026-11-24 — toda requisição tem deadline de 10s na borda (`middleware.Timeout`) e o deadline atravessa as chamadas gRPC; retry com backoff + circuit breaker no ViaCEP; RabbitMQ com reconexão e limite de entregas. Falta: retry nas chamadas gRPC internas — de propósito, só faria sentido em métodos idempotentes.)*
- [ ] Rodar teste de carga leve (ex: `k6` ou `hey`) no gateway pra validar que não quebra sob uso simultâneo básico
- [~] Revisão de segurança básica (secrets não hardcoded, HTTPS no ingress, rate limit simples no gateway)
  *(2026-11-24 — feitos: segredos só via env/.env (fora do git, `.env.example`, `gen-env.sh`), rate limit no login (5/min por IP → 429), JWT com algoritmo imposto (`alg:none` recusado), tokens de serviço Ed25519 com escopo entre serviços, cadastros só para `admin`. Falta: HTTPS no Ingress e TLS/mTLS na rede interna.)*

---

## 📚 Fase 8 — Documentação final e preparação da apresentação

- [ ] Montar portal VitePress (`docs/`) com estrutura de navegação (Visão Geral, ADRs, Serviços, Domínio)
- [ ] Gerar e publicar docs dos `.proto` via Buf no portal
- [ ] Publicar Swagger/OpenAPI do gateway no portal
- [~] Desenhar diagramas C4 finais (Context, Container, Component dos 4 serviços de domínio) em Mermaid
  *(2026-11-24 — `docs/diagramas.md`: arquitetura (nível container, com bancos/RabbitMQ/ViaCEP/Jaeger), dual-write × outbox, sequência da compra, topologia do RabbitMQ, cenário de falha, idempotência, estados do circuit breaker, token entre serviços, viagem do request ID/trace. Revisados os antigos: `contexto-c4.md` (seta purchasing→catalog, RabbitMQ agora é o estado atual), `modelo-dados.md` (outbox, safra, UNIQUE do lote, cliente marcado pós-MVP), `fluxos-usabilidade.md` (fluxo 1 assíncrono), `apresentacao.md` marcado como histórico, nota na ADR-0001. Falta só o nível Component, se fizer falta.)*
- [ ] Escrever página de domínio explicando lote, unidades de comercialização e conversão pra kg (pública, didática)
- [ ] Revisar todos os ADRs (status atualizado: aceito/superado)
- [x] Ambiente local completo para a apresentação (`docker compose up -d --build` na raiz)
  *(feito em 2026-11-23 — a apresentação final (semana de 2026-11-30) roda local, porque o cluster fica na rede da empresa. `compose.yaml`: 4 Postgres (um por serviço), RabbitMQ com management (15672), Jaeger (16686, recebe os traces OTLP), migrations como containers de execução única (`migrate/migrate`), `seed` com dados de demo (`deploy/local/`: admin@mtv.com.br e operador@mtv.com.br / admin123, 2 fornecedores — não é migration, não vai pra produção), os 5 serviços Go e o frontend (`NUXT_PUBLIC_API_BASE` passado como build arg; produção mantém o default do nip.io). Testado ponta a ponta: login → compra de 10 sacos de 50 kg → `201` → lote de 500 kg → evento processado pelo consumidor (`lots_already_existing: 1`), F5 em `/stock`, Swagger, CORS, 4 serviços aparecendo no Jaeger.)*
- [ ] Preparar roteiro de demo (login → cadastro → compra → recebimento → estoque atualizado em tempo real via evento)
- [ ] Preparar slides/material de apresentação acadêmica (arquitetura, decisões, aprendizados, o que ficou de fora)
- [ ] Gravar vídeo de backup da demo (caso algo falhe ao vivo no dia da apresentação)

---

## ❓ Decisões em aberto (hotspots)

Perguntas de negócio que preciso validar com a empresa antes (ou durante) de modelar certas partes com mais profundidade. Não bloqueiam o MVP — assumo a suposição mais simples e documento, mas preciso confirmar antes de ir pra produção real.

- [ ] Contratos de fornecimento de longo prazo ou só compra pontual por pedido?
- [ ] Múltiplos depósitos/armazéns ou depósito único no início?
- [x] Existe alçada de aprovação para pedidos de compra acima de um valor X? → **Não.** Resolvido em `docs/requisitos.md` (RF-PUR-1): compra lançada num único passo, sem aprovação.
- [ ] Existe limite de crédito por cliente (relevante pro futuro sales-service)?
- [ ] Frete: CIF ou FOB — quem contrata a transportadora?
- [ ] Quais formas de pagamento são aceitas (boleto, transferência, prazo)?
- [ ] Existe controle de qualidade no recebimento (umidade, impureza, quebra de grão)? Isso afeta o modelo de `Lot`?
- [x] Política de precificação: preço é por unidade de venda (fardo/saco/pacote) ou sempre por kg? O preço pode variar por lote (safra) ou é fixo por produto? → **Variável.** Resolvido em `docs/requisitos.md` (RF-VEN-1/RN5): preço é sempre manual, decidido pedido a pedido, não é fixo por produto.

---

## 🔮 Backlog pós-MVP

Serviços que ficam pra depois da apresentação, sem detalhamento de tarefas ainda — só o escopo alto nível:

- **partners-service** — cadastro de fornecedores e clientes (hoje simplificado como referência solta em purchasing/sales)
- **sales-service** — pedidos de venda, expedição, integração com inventory pra baixa de estoque por lote
- **financial-service** — contas a pagar/receber, conciliação, vinculado a purchasing e sales
- **fiscal-service** — emissão de NFe via Focus NFe (ou similar), vinculado a sales e financial
- **notification-service** — notificações (email/whatsapp) de eventos de negócio (pedido aprovado, NFe emitida, etc.)
- **assistant (chat com IA)** — *(ideia do usuário, 2026-10-21; decidido deixar por último)* um chat onde dá pra fazer pelo texto tudo que o sistema faz ("lança a compra da NF 123", "quanto tenho de parboilizado?"). Agente de IA com *tool use*: cada ferramenta é uma rota do api-gateway que já existe. Questões a decidir na hora: (1) **permissão** — usar o JWT do usuário logado, pra o `RequireRole` valer igual no chat; (2) **confirmação** antes de qualquer escrita (consulta roda direto, lançamento mostra resumo e pede "confirma?"); (3) onde mora — provável `assistant-service` novo falando com o gateway como qualquer cliente. Pré-requisitos que ajudam: OpenAPI/Swagger do gateway (vira a definição das ferramentas) e as mensagens de erro claras (o modelo usa pra se corrigir)

---

## 🔗 Referências úteis

- [gRPC-Go](https://grpc.io/docs/languages/go/) — documentação oficial gRPC para Go
- [GORM](https://gorm.io/docs/) — ORM em Go, mapeamento de structs e queries
- [RabbitMQ Docs](https://www.rabbitmq.com/docs) — mensageria (exchanges, filas, publisher confirms)
- [OpenTelemetry Go](https://opentelemetry.io/docs/languages/go/) — instrumentação e tracing distribuído
- [Focus NFe — Documentação da API](https://focusnfe.com.br/doc/) — emissão de NFe via API terceira
- [Nuxt 3](https://nuxt.com/docs) — framework Vue
- [PrimeVue](https://primevue.org/) — biblioteca de componentes
- [Naive UI](https://www.naiveui.com/) — biblioteca de componentes (alternativa)
- [VitePress](https://vitepress.dev/) — portal de documentação
- [Buf Docs](https://buf.build/docs/) — lint, breaking change detection e geração de docs de proto
- [golang-migrate](https://github.com/golang-migrate/migrate) — migrations de banco
- [ADR - Documenting Architecture Decisions (Michael Nygard)](https://cognitect.com/blog/2011/11/15/documenting-architecture-decisions) — formato original de ADR
