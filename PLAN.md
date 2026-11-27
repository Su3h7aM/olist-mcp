# Plano de implementação — Olist ERP MCP & Data Mirror

**Versão do plano:** 1.0 | **Data:** 2026-11-26 | **Status:** proposta para execução

## 1. Objetivo e instruções para o Codex

Construir uma plataforma própria de acesso às seis contas do Olist ERP, usando Go para os componentes desenvolvidos internamente, DeepORG (motor GraphJin) como interface MCP/GraphQL e PostgreSQL como armazenamento persistente. Entregar primeiro um MCP funcional sobre a API real, com OAuth automático e cache; evoluir depois para uma réplica relacional, histórico e recuperação de desastres.

**Comece pela fase 0 e implemente somente o escopo da v0.1 até que seus critérios de aceite sejam satisfeitos.** Não implemente a replicação antecipadamente. Inspecione o repositório existente antes de criar arquivos; preserve convenções já adotadas. Trabalhe em incrementos pequenos, com testes e documentação a cada incremento. Não invente configurações, endpoints, campos ou capacidades: valide contra a versão fixada das dependências e documentação oficial. Registre decisões em `docs/adr/`, pendências em `docs/status.md` e atualize este plano conforme evidências. Não use credenciais reais em testes automatizados, commits ou logs. Não faça alterações no ERP.

## 2. Requisitos e limites

- Uma conexão MCP para agentes autorizados consultarem seis contas independentes do Olist ERP API V3.
- Um único Gateway Go multi-conta, sem duplicar a implementação da API por empresa.
- OAuth 2.0 por conta, armazenamento seguro de credenciais, renovação automática e recuperação de falhas.
- Respeitar limites de requisições por conta, compartilhados com outros aplicativos do ERP.
- Cache do DeepORG na primeira versão, desde que comprovadamente aplicável às operações remotas e isolado por conta e autorização.
- Docker Compose, serviços isolados, rede privada, volumes persistentes e versões fixadas.
- O MCP cobre toda a API do Olist: leitura, escrita e exclusão. A leitura é construída primeiro. O acesso de cada cliente é limitado por configuração; escrita e exclusão nunca são liberadas por padrão (D0047).
- A versão final deve consultar dados locais sem acessar o Olist para registros já replicados, suportar análises entre empresas e preservar histórico e backups independentes.
- A réplica cobre apenas dados acessíveis pela API/exportações autorizadas. Não equivale a uma cópia integral ou restaurável do ERP original.

## 3. Arquitetura e evolução

### v0.1 — MCP direto, sem replicação

```mermaid
flowchart TD
    A[Agentes MCP] --> D[DeepORG: MCP / GraphQL / cache]
    D --> G[Gateway Go: OAuth / proxy / rate limit]
    G --> O[Olist API V3: seis contas]
    G --> P[(PostgreSQL: contas e tokens)]
    D -. opcional .-> R[(Redis: cache)]
```

PostgreSQL já nasce na v0.1 para persistir contas e tokens; não armazena dados comerciais replicados nesta etapa. Se a versão escolhida do DeepORG exigir banco para inicialização ou metadados, criar banco e usuário separados no mesmo serviço PostgreSQL. Inicialmente usar cache em memória se suportado; Redis entra por perfil opcional após validação. Não desenvolver servidor MCP próprio nem fazer fork do DeepORG.

### Arquitetura alvo — v1.0

```mermaid
flowchart TD
    A[Agentes MCP] --> D[DeepORG]
    D --> P[(PostgreSQL: réplica / views)]
    D -->|consulta ao vivo explícita| G[Gateway Go]
    S[Sync Engine Go / workers] -->|cliente compartilhado| G
    G --> O[Olist API V3: seis contas]
    O -. webhooks se suportados .-> S
    S --> P
    S --> H[(Histórico e JSON bruto)]
    P --> B[Backups externos / PITR]
    H --> B
    D -. opcional .-> R[(Redis)]
```

O Gateway e o Sync Engine compartilham autenticação e orçamento de chamadas por conta. Preferir inicialmente um único processo Go modular; workers separados são possíveis mais tarde, desde que rate limit e renovação sejam coordenados entre processos. DeepORG continua independente e consulta PostgreSQL com usuário somente leitura. Consultas ao vivo permanecem explícitas, sem fallback silencioso. O contrato lógico do MCP deve ser preservado quando viável; mudanças incompatíveis devem ser versionadas.

## 4. Stack e layout propostos

| Componente | Escolha inicial |
|---|---|
| Gateway / sincronizador | Go estável, `net/http`, `httputil.ReverseProxy` ou transport próprio |
| OAuth | `golang.org/x/oauth2` + persistência e coordenação próprias |
| Rate limit / concorrência | `golang.org/x/time/rate`, `x/sync` |
| Banco | PostgreSQL, `pgx`, migrações SQL com Goose (ou padrão existente) |
| MCP | DeepORG upstream, imagem oficial com tag/digest fixado |
| Fila futura | River sobre PostgreSQL, após validar requisitos de jobs |
| Cache | DeepORG em memória; Redis opcional |
| Backup futuro | armazenamento de objetos independente, criptografado e versionado; PostgreSQL PITR |
| Observabilidade | `slog`, métricas Prometheus, OpenTelemetry opcional |
| Testes | `go test`, `httptest`, integração PostgreSQL/Compose |

```text
.
├── cmd/gateway/main.go
├── internal/
│   ├── accounts/        # cadastro e identidade das seis contas
│   ├── oauth/           # consentimento, refresh e estado
│   ├── olist/           # cliente e transporte compartilhado
│   ├── proxy/           # HTTP, allowlist e roteamento
│   ├── ratelimit/       # orçamento por conta
│   ├── storage/         # persistência PostgreSQL
│   ├── config/
│   ├── telemetry/
│   └── sync/            # somente em fase futura
├── migrations/
├── deeporg/
│   ├── config/
│   ├── specs/upstream/  # spec original, versionada quando permitido
│   ├── specs/generated/ # specs adaptadas por conta
│   └── queries/
├── scripts/
├── tests/integration/
├── docs/adr/
├── docs/status.md
├── compose.yaml
├── Dockerfile
├── .env.example
├── .gitignore
├── README.md
└── PLAN.md
```

A estrutura é sugestão; não criar diretórios vazios de fases futuras sem necessidade. Usar `account_id` estável, não CNPJ nem token, como chave interna.

## 5. Fase 0 — spike de compatibilidade (bloqueia implementação definitiva)

- [ ] Fixar versões Go, PostgreSQL e DeepORG; verificar licença, imagem oficial, arquitetura CPU e documentação correspondente.
- [ ] Obter OpenAPI 3.x oficial da API V3 do ERP; verificar licença, versão, rotas, schemas, paginação e segurança. Se não houver arquivo utilizável, criar spec mínima revisada com referências oficiais, sem inventar contrato.
- [ ] Subir DeepORG com API simulada (duas contas, IDs iguais e respostas diferentes); confirmar se fonte exclusivamente API funciona ou requer banco auxiliar.
- [ ] Confirmar importação, nomes dos roots, suporte a GET list/detail, parâmetros, envelopes de resultados, paginação e ferramentas MCP. Registrar operações ignoradas pelo importador.
- [ ] Testar seis specs geradas a partir de uma fonte canônica, URLs fixas distintas e nomes/operation IDs sem colisão. Validar alternativa com múltiplas fontes se necessário.
- [ ] Confirmar config real de cache, TTL, backend memória/Redis, caching de roots remotos vs joins, segregação por fonte e papel, comportamento de revalidação e observabilidade de hits.
- [ ] Validar autenticação MCP e RBAC por conta; desativar ferramentas administrativas, agente interno e mutações desnecessárias. Não publicar MCP sem autenticação.
- [ ] Confirmar fluxo OAuth, endpoints de autorização/token, validade, rotação e comportamento de erro em documentação Olist e teste autorizado com uma conta.
- [ ] Documentar resultados em `docs/spike.md`, incluindo comandos reproduzíveis, versões e limitações.

**Saída:** consulta MCP de leitura em API simulada e decisão baseada em evidência sobre cache e configuração multi-conta. Se cache nativo remoto não funcionar, manter funcionalidade sem cache e abrir ADR para cache controlado no Gateway; não declarar ganho inexistente. Se isolamento não for comprovado, desabilitar cache para as operações afetadas. Se um DeepORG não conseguir isolar as seis fontes, avaliar configuração alternativa ou instâncias separadas antes de avançar.

## 6. Fase 1 — v0.1: Gateway Go multi-conta

### 6.1 Cadastro e persistência

- [ ] Criar migrations para `accounts`, `oauth_credentials` e estado temporário de autorização. Campos conceituais: UUID, slug único, nome, status, client ID, segredo criptografado, access/refresh tokens criptografados, expiração, versão do token e timestamps.
- [ ] Separar chaves de criptografia do banco; usar AEAD (ex.: AES-GCM), nonce único, identificação da chave e procedimento de rotação. Injetar segredo via arquivo montado/secret manager; nunca versionar valores reais.
- [ ] Cadastro administrativo por CLI ou interface protegida; evitar endpoint administrativo exposto sem necessidade.
- [ ] Registrar uma aplicação privada por conta Olist com permissões de leitura e redirect URI exata. Validar disponibilidade dos módulos e limites reais de cada conta.

### 6.2 OAuth 2.0

- [ ] Implementar authorization code conforme Olist; `state` aleatório, expiração, uso único e vinculação à conta e sessão administrativa; PKCE se suportado pelo provedor.
- [ ] Callback HTTPS em produção, troca de código e persistência atômica de access token, refresh token e expiração. Confirmar identidade da conta através de endpoint oficial antes de ativar.
- [ ] Renovar antes da expiração quando necessário, com margem configurável, usando relógio injetável para testes. Avaliar renovação preventiva para contas ociosas conforme política real do provedor.
- [ ] Serializar refresh por conta; usar lock local para processo único e lock PostgreSQL ou proprietário único de refresh para múltiplas instâncias. Releia estado após adquirir lock. Persistir novo par antes de liberar consumidores.
- [ ] Tratar rotação de refresh token como hipótese conservadora até teste oficial. Não reutilizar automaticamente refresh antigo após resultado ambíguo; falha entre renovação externa e commit local pode exigir novo consentimento. Registrar estado `reauthorization_required` e alertar operador.
- [ ] Em 401, renovar no máximo uma vez quando houver evidência de token inválido; não entrar em loop e distinguir falta de permissão. Falha de uma conta não derruba outras.

### 6.3 Proxy HTTP e limites

Contrato interno proposto: `GET /v1/accounts/{slug}/<rota-oficial-olist>`. Prefixo removido pelo Gateway; host upstream fixo por configuração confiável. Exemplo de rota só deve ser publicado após conferir a spec oficial.

- [ ] Resolver slug exclusivamente contra contas cadastradas; nenhum token em URL, argumentos MCP ou resposta.
- [ ] Exigir autenticação serviço-a-serviço e autorização da conta; rede privada não substitui autenticação. DeepORG aplica RBAC dos usuários e o Gateway valida a identidade do serviço e fontes permitidas.
- [ ] Permitir somente GETs explicitamente aprovados (health/admin separados); rejeitar path traversal, URLs absolutas, host arbitrário, redirects inseguros e headers de credenciais fornecidos pelo usuário. Preservar parâmetros válidos e códigos de status; limitar tamanho de respostas e timeouts.
- [ ] Rate limiter e concorrência separados por conta. Configurar orçamento abaixo da cota real, reservando capacidade para outras integrações; começar conservadoramente. Token bucket com burst pequeno, respeitando janela do provedor; não presumir cota baseada apenas no plano nominal.
- [ ] Respeitar `Retry-After` quando presente, backoff exponencial com jitter e tentativas limitadas para 429/5xx/erros transitórios em leituras. Cada tentativa consome orçamento. Propagar erros claros quando esgotar prazo.
- [ ] Instrumentar requisições, latência, 429, espera por limite, refresh e estado de conexão; não logar payloads sensíveis, tokens ou dados pessoais. IDs de correlação sem segredos.
- [ ] Health/readiness e encerramento gracioso; readiness não deve depender de todas as seis contas estarem autorizadas.

**Testes:** seis contas simuladas, mesmo ID externo em contas diferentes, refresh concorrente, restart com tokens persistidos, 401/403/429/5xx, timeout, falha de gravação após refresh, autorização negada, SSRF/path traversal, cancelamento de contexto e ausência de credenciais em logs.

## 7. Fase 2 — v0.1: DeepORG, MCP e cache

- [ ] Gerar seis specs a partir do contrato canônico, substituindo base URL por rota interna fixa da conta e aplicando namespace estável (ex.: `empresa_01`, `empresa_02`). Automação determinística, sem copiar manualmente centenas de operações.
- [ ] Remover/ajustar esquemas OAuth upstream na spec adaptada para refletir autenticação interna do Gateway. Não encaminhar tokens do Olist ao DeepORG nem ao agente. Configurar credencial serviço-a-serviço fixa, conforme suporte da versão.
- [ ] Expor inicialmente pedidos, contatos, produtos e estoque, incluindo listagem e detalhe quando suportados. Expandir para demais GETs aprovados após validar importação, paginação e permissões; endpoints binários ou não importáveis ficam documentados para futura integração específica.
- [ ] Configurar regras por papel e conta; começar com papel leitor autorizado às seis empresas e papel de teste restrito a uma. Testar descoberta de catálogo, consultas salvas e GraphQL dinâmico validado, se habilitado; impor limites de consulta, paginação e tamanho de resposta. Desativar alterações de configuração do DeepORG. Ferramentas de escrita só na etapa de escrita, liberadas por papel (D0047).
- [ ] Configurar cache nativo para os reads elegíveis. Não usar `token_from_request` para os tokens Olist: a documentação do GraphJin indica que fontes com credenciais pessoais encaminhadas não são cacheadas. O Gateway resolve OAuth internamente.
- [ ] Propor TTLs iniciais configuráveis: estoque 15–30 s, pedidos 30–60 s, produtos e contatos 2–5 min, apenas se a granularidade disponível permitir. Caso contrário, adotar TTL global conservador de 30 s e medir. São parâmetros de partida, não SLA. Desabilitar stale-while-revalidate quando a atualidade for crítica; não servir erro de autorização ou resposta parcial como sucesso cacheado.
- [ ] Verificar que a chave efetiva de cache separa conta/fonte, operação, parâmetros, seleção de campos e contexto de permissão quando relevante; testar alteração de papel e revogação de acesso. Não compartilhar cache entre escopos incompatíveis. Redis é opcional e não é backup.
- [ ] Validar cache frio/quente com contagem de requisições no upstream simulado e medir p50/p95, latência, hits/misses e redução de chamadas. Se necessário, validar Redis via perfil Compose; documentar como limpar/inutilizar cache após mudanças de configuração.
- [ ] Conectar Codex ao endpoint MCP HTTP, conforme documentação da versão fixada. Exemplo local, ajustado à autenticação configurada:

```sh
codex mcp add olist --url http://localhost:8080/api/v1/mcp
```

- [ ] Validar `initialize`, descoberta de ferramentas e consultas por conta, inclusive paginação e resultados incompletos. Não prometer agregações completas entre empresas sem percorrer todas as páginas necessárias. Instruir o agente a identificar empresa, filtros, intervalo e completude das respostas.
- [ ] Testar uma conta real autorizada antes de cadastrar as outras cinco. Fazer rollout progressivo e verificar orçamento de chamadas em cada uma.

**Critérios de aceite da v0.1:**

- `docker compose up -d --build` inicia os três serviços básicos de forma reproduzível, após configurar secrets e autorização inicial.
- As seis contas estão identificadas e consultáveis pelo mesmo MCP; IDs externos coincidentes não misturam dados.
- Tokens sobrevivem a restart; renovação ocorre sem intervenção normal e sem corrida por conta. Falha de uma conta não bloqueia as demais.
- Agente autorizado consulta pedido, cliente e produto da empresa escolhida; usuário restrito não consegue consultar outra conta, nem por catálogo, cache ou GraphQL.
- Nenhuma operação de escrita no ERP está liberada por padrão; quando liberada, só por credencial, conta e operação (D0047).
- Repetir uma consulta cacheável dentro do TTL reduz comprovadamente chamadas upstream; se não comprovado, release com cache desabilitado e limitação explícita, não considerar o requisito de cache concluído.
- Respostas 429, paginação, indisponibilidade e credenciais expiradas são tratadas e não produzem resultados falsamente completos.
- README inclui cadastro das seis contas, comandos de autorização, conexão MCP, diagnóstico e revogação. Testes automatizados passam; teste manual real documentado sem dados pessoais ou segredos.

**Fora do escopo v0.1:** carga histórica, tabelas comerciais locais, webhooks, jobs de replicação, backup comercial, consultas offline garantidas. Escritas vêm logo depois da leitura (D0047). O Olist permanece fonte de verdade; cache é temporário e pode desaparecer em restart.

## 8. Infraestrutura e implantação

| Serviço Compose | v0.1 | v1.0 | Exposição |
|---|---|---|---|
| `gateway` | obrigatório | obrigatório | interno; callback OAuth protegido via ingress |
| `deeporg` | obrigatório | obrigatório | MCP autenticado via HTTPS em produção |
| `postgres` | obrigatório | obrigatório | rede privada, volume persistente |
| `redis` | perfil opcional | opcional | rede privada, sem porta pública |
| `worker` | não | opcional | rede privada; mesmo código Go |
| backup/monitoramento | operacional básico | obrigatório para backup, métricas | conforme implantação |

- Dockerfile multi-stage, usuário não-root quando compatível, imagens com versões/digests fixos, healthchecks e limites de recursos adequados ao host.
- Redes separadas conforme necessidade: Gateway com saída ao Olist, banco/cache internos, entrada pública apenas por proxy TLS ou ingress existente. No desenvolvimento publicar MCP em loopback; callback OAuth conforme exigências do provedor. Não publicar PostgreSQL/Redis.
- Volumes nomeados para banco e metadados necessários; configs/specs read-only; secrets montados fora do repositório. A chave de criptografia deve ter recuperação segura independente.
- Bancos/roles separados para credenciais, metadados DeepORG e futura réplica. DeepORG nunca deve ter acesso às tabelas de tokens, filas internas ou payloads brutos sensíveis. Usar grants e views, não apenas ocultação de catálogo.
- CI: format, vet, testes unitários e integração, `go test -race ./...`, build de imagem, validação de Compose e secret scanning. Teste de integração com servidor Olist falso, sem depender de credenciais externas.
- Documentar upgrade/rollback do DeepORG e migrations; não usar tag `latest` em produção. Backup das configurações e credenciais criptografadas já na v0.1, sem confundir com backup dos dados comerciais.

## 9. Fase 3 — v0.2: fundação da réplica

- [ ] Inventariar cada recurso da API V3 em `docs/resource-matrix.md`: listagem, detalhe, IDs, paginação, filtros, data de alteração, ordenação, exclusões, webhooks, permissões, volume e custos. Classificar como replicável, parcial ou indisponível.
- [ ] Priorizar pedidos/itens, contatos e produtos; depois estoque, fiscal, contas a pagar/receber e demais recursos autorizados. XML/PDF e anexos exigem fluxo de coleta separado se expostos.
- [ ] Definir modelo PostgreSQL por recurso. Chaves compostas `(account_id, external_id)` e FKs incluindo `account_id`; não mesclar clientes/SKUs de contas diferentes automaticamente. Para consolidação, criar mapeamento explícito de produtos/empresas.
- [ ] Guardar JSON bruto original com conta, recurso, ID, instante de coleta, hash e versão do schema; manter histórico por mudança material. Projetar retenção e minimização conforme LGPD e regras empresariais.
- [ ] Modelar camada relacional atual (pedidos, itens, produtos, contatos) com valores monetários `numeric`, moeda e timezone explícitos, índices por conta/data/ID. Preservar valores históricos da transação, não substituir preço de venda pelo preço atual do produto.
- [ ] Criar interface Go de conector com operações list/get e capacidades por recurso, sem abstrações desnecessárias. Reusar o cliente OAuth/rate limiter do Gateway.
- [ ] Implementar fila durável no PostgreSQL (River candidato), jobs idempotentes, prioridades, tentativas, dead-letter, lease/lock e checkpoints por conta/recurso. Sincronização não deve depender de consultas do agente.
- [ ] Separar schema de integração, raw/history e views de leitura. Configurar permissões por conta no DeepORG e no banco onde viável.

**Aceite:** ingestão de fixtures representativas nas tabelas locais, reexecução sem duplicatas, rollback transacional, ausência de cruzamento de contas e histórico preservado após alteração de registro.

## 10. Fase 4 — v0.3: sincronização contínua

### Carga inicial (full sync)

- [ ] Percorrer todas as páginas permitidas de cada conta/recurso, persistindo checkpoint somente após commit dos dados/jobs correspondentes. Se listagem retornar dados resumidos, enfileirar detalhes necessários.
- [ ] Deduplicar jobs de detalhe por conta/recurso/ID; limitar concorrência, não buscar repetidamente o mesmo produto/contato se já atualizado. Registrar cobertura e contagens por execução.
- [ ] Começar por uma conta piloto; coletar estimativa real de volume/custo, depois habilitar as demais. Manter carga histórica com prioridade inferior às atualizações recentes.

### Incremental e reconciliação

- [ ] Usar filtros de alteração e cursor estável quando existirem; janela de sobreposição, desempate por ID e deduplicação. Só avançar watermark após sucesso integral. Se API não suportar alteração incremental confiável, usar polling/reconciliação com custo documentado.
- [ ] Capturar eventos via webhook somente onde oficialmente suportados; validar origem/assinatura conforme provedor, deduplicar, persistir antes de confirmar recebimento e buscar registro atualizado quando necessário. Não depender exclusivamente de eventos.
- [ ] Rodar reconciliação periódica por conta/recurso; detectar divergências e exclusões com evidência suficiente. Não inferir exclusão por página incompleta, falha, filtro ou falta de permissão. Marcar tombstones, preservar versões conforme política de retenção.
- [ ] Impedir que evento antigo sobrescreva estado mais recente (versão upstream quando confiável; caso contrário, coordenar coleta/ordenação e reconciliar). Fazer backfill/reprocessamento sem consumir toda a cota.
- [ ] Prioridades: atualização urgente autorizada, eventos, incremental, carga histórica e reconciliação, com proteção contra starvation. Rate limit global por conta compartilhado entre tráfego ao vivo e sync.
- [ ] Expor métricas e status de `last_successful_sync`, lag, cobertura, falhas, backlog, registros coletados/alterados e estado da conta. Diferenciar nunca sincronizado, parcial, desatualizado e completo até watermark.

**Aceite:** piloto real com carga inicial e incremental verificados contra ERP; restart no meio do processamento retoma sem perda/duplicação; atualização e exclusão simuladas preservam histórico; indisponibilidade não destrói a réplica; orçamento API observado e fila recuperável.

## 11. Fase 5 — v0.4: MCP sobre PostgreSQL

- [ ] Adicionar fonte PostgreSQL ao DeepORG com usuário read-only dedicado, acesso às views/tabelas comerciais aprovadas, nenhuma permissão sobre segredos ou tabelas administrativas.
- [ ] Publicar relações entre pedidos, itens, produtos e contatos; testar consultas SQL geradas, filtros, agrupamentos, limites e paginação. Criar views para indicadores consolidados com definições de negócio documentadas (cancelamentos, devoluções, descontos, datas e moeda).
- [ ] Usar réplica como fonte padrão para análises históricas; separar roots/queries ao vivo e locais. Informar atualidade, cobertura e origem por conta. Não esconder dados ausentes com zero.
- [ ] Manter contratos existentes quando possível; publicar mapa de migração se nomes ou semânticas mudarem. Testar paridade com consultas diretas em intervalos fechados.
- [ ] Revisar invalidação de cache: alterações realizadas pelo sync fora do DeepORG podem não disparar invalidação automática. Validar mecanismo da versão; usar TTL curto, invalidação explícita se suportada ou desabilitar cache para consultas afetadas.
- [ ] Simular API Olist indisponível e verificar que consultas locais continuam funcionando, com aviso de desatualização. Não fazer fallback remoto automático que consuma cota ou esconda falhas de cobertura.

**Aceite:** consultar histórico de pedidos cruzado com clientes/produtos e faturamento consolidado das seis contas sem chamadas ao Olist para dados replicados; plano de consulta e latência medidos; integridade e isolamento comprovados.

## 12. Fase 6 — v1.0: backup independente e operação confiável

- [ ] Definir RPO (perda aceitável) e RTO (tempo de restauração) com o negócio. Proposta inicial para validação: RPO do banco de até 1 h, RTO de até 4 h; lag da origem é medido separadamente e pode superar o RPO do banco.
- [ ] Configurar backup físico PostgreSQL e arquivamento WAL/PITR (ex.: pgBackRest ou ferramenta equivalente), além de exportação lógica periódica quando útil. Armazenar fora do host/conta de infraestrutura principal, com criptografia, controle de acesso, versionamento e proteção contra exclusão acidental.
- [ ] Preservar payloads brutos, versões e documentos fiscais disponíveis; checksum, manifestos, contagens, referência à conta/recurso e data. Definir retenção e expurgo compatíveis com obrigações fiscais, privacidade e LGPD; não prometer retenção infinita de dados pessoais.
- [ ] Backup de configs, specs, migrações e chaves via procedimento separado seguro. Testar restauração em ambiente isolado com MCP, sem conectar automaticamente ao ERP nem reusar tokens antigos de forma insegura; reautorizar contas quando necessário.
- [ ] Testar perda do host, corrupção, exclusão upstream, restauração PITR, perda de credenciais e indisponibilidade prolongada do Olist. Medir RPO/RTO reais; corrigir desvios.
- [ ] Criar runbooks e alertas para lag, 429 persistente, falha OAuth, crescimento de disco, backups vencidos, fila e reconciliação. Definir responsáveis e periodicidade de restore drills.
- [ ] Documentar cobertura final e exclusões: o que pode ser reconstruído localmente, o que nunca foi exposto pela API e o que depende de exportação adicional. A operação transacional do Olist não é substituída automaticamente.

**Aceite final:** restauração comprovada em infraestrutura independente; consultas MCP sobre dados recuperados sem Olist; histórico anterior a alterações/exclusões preservado dentro da política definida; relatório de cobertura por conta/recurso e métricas operacionais disponíveis.

## 13. Escrita controlada

Decidido em D0047: o MCP cobre toda a API, e a escrita vem depois da leitura, não depois da v1.0. Requisitos: permissão por credencial, conta e operação, distinção entre leitura e escrita para o host do MCP pedir confirmação, sem repetição automática de escrita incerta, confirmação humana para ações sensíveis, auditoria, idempotência, tratamento de efeitos externos e atualização da réplica após sucesso. O Olist continua sistema transacional primário. Nunca permitir escrita direta na réplica para simular alteração no ERP.

## 14. Backlog inicial em ordem de execução

| ID | Entrega | Dependência |
|---|---|---|
| P0-01 | Repositório, versões, Compose mínimo e documentação | nenhuma |
| P0-02 | Mock Olist e spike DeepORG/MCP/OpenAPI | P0-01 |
| P0-03 | Spike cache e isolamento por fonte/role | P0-02 |
| P0-04 | Validar OAuth e spec oficial Olist | acesso autorizado |
| P1-01 | Config, migrations e armazenamento de contas | P0-01 |
| P1-02 | OAuth callback e persistência criptografada | P1-01, P0-04 |
| P1-03 | Refresh seguro e testes concorrentes | P1-02 |
| P1-04 | Proxy GET, allowlist, rate limit e retries | P1-03 |
| P1-05 | Segurança, métricas e testes de integração | P1-04 |
| P1-06 | Gateway como hub: config por ambiente, catálogo de operações, credenciais e permissões, log de acesso, dashboard (D0041–D0046; issues 0016–0020) | P1-05 |
| P2-01 | Geração das seis specs e configuração DeepORG | P0-02, P1-06 |
| P2-02 | Cache, RBAC, MCP autenticado e testes | P0-03, P2-01 |
| P2-03 | Piloto uma conta real e rollout seis contas | P1-05, P2-02 |
| P2-04 | README/runbooks, CI e aceite v0.1 | P2-03 |
| P3+ | Inventário, réplica, sync, consultas locais e backup | aceite v0.1 |

**Primeiro comando ao Codex:** leia este plano, inspecione o repositório e inicie P0-01/P0-02. Entregue Compose mínimo com mock, prova reproduzível de consulta MCP e relatório de compatibilidade. Não avance para ingestão/replicação. Quando uma dependência exigir credenciais ou consentimento real, pare apenas essa parte, documente a configuração pendente e continue os testes com mocks.

## 15. Decisões pendentes e riscos

| Questão | Tratamento |
|---|---|
| Versão exata DeepORG e sintaxe config | validar no spike; não usar exemplos conceituais como config garantida |
| Cache de roots remotos, isolamento e TTL | medir e testar; fallback sem cache ou ADR para cache Gateway |
| OpenAPI oficial e operações importáveis | obter, versionar e listar gaps; adapter mínimo quando necessário |
| OAuth/refresh e cotas reais das seis contas | validar com documentação e consentimento; orçamento configurável |
| Domínio, TLS, IdP e nomes das empresas | usuário/infra devem fornecer; usar slugs fictícios em testes |
| Cobertura de exclusões e incremental | matriz por recurso; reconciliação e tombstones seguros |
| Retenção, LGPD, RPO/RTO, storage externo | acordar antes da v1.0; não assumir requisitos legais ou SLA |
| Crescimento do banco e custo de carga | medir piloto; índices, particionamento e retenção conforme evidências |

## 16. Referências técnicas

Verificadas em documentação pública em 2026-11-26; conferir novamente contra as versões efetivamente instaladas. Nenhum teste com credenciais reais foi executado na elaboração deste plano.

- [DeepORG — motor open source, Go, cache e imagem Docker](https://deeporg.io/why/open-engine/)
- [DeepORG — instalação](https://deeporg.io/start/install/)
- [DeepORG — MCP](https://deeporg.io/agentic/mcp/)
- [GraphJin — OpenAPI Config, autenticação de saída e credenciais por requisição](https://graphjin.com/configure/openapi-config/)
- [GraphJin — integração OpenAPI](https://graphjin.com/integrations/openapi/)
- [GraphJin — repositório e configuração](https://github.com/dosco/graphjin/blob/master/CONFIG.md)
- [Olist ERP — aplicativos API V3, permissões e cotas](https://ajuda.olist.com/hubs-e-plataformas-via-api/aplicativos-api-v3-configuracoes-e-utilizacao)
- [Go OAuth2](https://pkg.go.dev/golang.org/x/oauth2)
- [River](https://github.com/riverqueue/river)
- [PostgreSQL — backup contínuo/PITR](https://www.postgresql.org/docs/current/continuous-archiving.html)

