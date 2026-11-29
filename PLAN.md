# Plano de implementação — Gateway Olist: réplica, API espelho e MCP

**Versão do plano:** 2.0 | **Data:** 2026-11-27 | **Status:** em execução

Direção: D0050. Forma da API, do MCP, da réplica, das permissões e da escrita: D0051. Desenho: `ARCH.md`.

## 1. Objetivo

Um serviço Go (o Gateway) e um PostgreSQL. O Gateway conecta as contas do Olist ERP API v3 (seis hoje), mantém uma réplica relacional dos dados e serve esses dados de duas formas:

- **API HTTP com as mesmas capacidades da API oficial:** todos os recursos, filtros, dados e operações documentados, com o mesmo significado, sob os nossos nomes em inglês `snake_case` (D0062, D0063). Muda a autenticação (credencial do Gateway) e a escolha de conta (parâmetro `accounts`; sem ele, todas as contas liberadas para a credencial).
- **MCP próprio, pensado para agentes:** ferramentas por tarefa, filtros tipados e agregações, rótulos em inglês em vez de códigos, anotações de leitura, escrita e exclusão. Ninguém envia SQL nem GraphQL.

A réplica serve para ter backup sob nosso controle, ler sem o limite de requisições do Olist e fazer consultas relacionais entre tabelas e contas.

Trabalhe em incrementos pequenos, com testes e documentação. Não invente endpoints, campos ou comportamento do Olist: valide contra a spec oficial e `docs/olist-api.md`. Não use credenciais reais em testes, commits ou logs. Testes usam o fake Olist (`tests/mockolist`).

## 2. Requisitos e limites

- Um Gateway Go multi-conta, sem duplicar a implementação da API por empresa.
- OAuth 2.0 por conta, armazenamento selado de tokens, renovação automática e recuperação de falhas (feito).
- Respeitar o limite de requisições de cada conta, compartilhado com outros apps; a sincronização nunca trava requisições ao vivo nem escritas.
- Leitura pela réplica. Registro ou recurso ainda não replicado: o Gateway busca no Olist, grava na réplica e responde (sincronia sob demanda). A API e o MCP sempre respondem, com ou sem réplica completa.
- Escrita primeiro no Olist; depois, o registro é lido do Olist, gravado na réplica e a resposta volta. O que conta é o sucesso no Olist: se a leitura ou a gravação na réplica falhar, a resposta é o sucesso com o ID, e a sincronia ou a próxima leitura leva o registro para a réplica. Nada é escrito só na réplica.
- Cobertura de toda a API do Olist (leitura, escrita, exclusão), limitada por credencial; nada liberado por padrão (D0047).
- Uma cópia por conta, também no multi-empresa do Olist (D0050).
- Permissões iguais na API e no MCP: contas, módulos do aplicativo Olist (leitura, incluir/editar, excluir), filtros fixos e log de acesso (D0065).
- Backup da réplica fora do host, com restauração testada.
- A réplica cobre só o que a API expõe. Não é uma cópia integral do ERP.

## 3. Arquitetura

Ver `ARCH.md`. Resumo:

```text
Agentes (MCP) e parceiros (API espelho) ──► Cloudflare Tunnel ──► Gateway Go
Gateway ──► PostgreSQL: schema replica (dados) e schema de controle (contas, tokens, credenciais, logs, jobs)
Gateway ──► Olist API v3 (sync, sincronia sob demanda, escrita), OAuth por conta
```

Leitura dentro do Gateway por SQL próprio sobre pgx, atrás de `internal/query`. Cada consulta sai do catálogo e da permissão da credencial: tabelas, colunas, junções, predicados e filtros fixos. Ninguém envia SQL nem GraphQL.

## 4. Stack

Go (última versão estável), PostgreSQL, pgx v5, `x/oauth2`, `x/time/rate`, templ, Datastar, Tailwind (D0035, D0045). O SDK MCP é o oficial em Go (D0053). Todas as dependências na última versão estável, com versão exata (D0048).

## 5. Fases

Ordem pelo caminho mais lógico até algo funcionando (D0051).

### Fase A — feito

Gateway multi-conta: contas, OAuth com PKCE, tokens selados, renovação, orçamento por conta, retries, catálogo de operações, credenciais com permissões e filtros fixos, log de acesso, auditoria, dashboard com login.

### Fase B — fundação

- Migrações do schema `replica` e do papel só leitura.
- Camada de política (`internal/policy`) única para API e MCP.
- Orçamento com leitura e escrita separadas e filas de prioridade (ao vivo e escrita, sob demanda, sync).
- Jobs duráveis no PostgreSQL (lease, checkpoint na mesma transação).
- Catálogo de rótulos e vocabulário de nomes a partir da spec: inglês `snake_case`, arquivo revisado e teste de cobertura (D0063, issue 0059). Inclui o mapa de cada operação para o módulo do aplicativo Olist (D0065).

### Fase C — primeira fatia completa: pedidos

- Tabelas de pedidos, itens, contatos, produtos (e o que os pedidos referenciam).
- Carga inicial em duas fases (listagem, depois detalhes por prioridade), incremental com janelas sobrepostas, sincronia sob demanda.
- API de pedidos com `accounts`, servida pela réplica, com testes de paridade de dados (registros e valores) contra o fake Olist.
- Status da sincronia por conta e recurso no dashboard.

### Fase D — MCP

- SDK MCP oficial em Go (D0053), já fixado.
- MCP próprio no listener da API, com a credencial do Gateway: uma consulta tipada compilada para um SQL sobre a réplica (D0064), superfície derivada dos descritores (0060), rótulos em inglês, anotações, limites duros (D0066).

### Fase E — escrita

- Caminho de escrita com log durável (intenção e resultado do Olist; depois, leitura do registro e gravação na réplica, sem mecanismo extra se falharem), sem reenviar escrita incerta.
- Rotas de escrita no espelho e ferramentas de escrita no MCP, liberadas por credencial.
- Teste manual em produção, com registro de teste criado e excluído (`docs/status.md`).

### Fase F — cobertura e operação

- Demais recursos (contas a receber e a pagar, estoque, notas, financeiro, ...), reconciliação de exclusões (duas varreduras completas), histórico opcional.
- Backup criptografado fora do host, PITR, teste de restauração antes do piloto real.
- Piloto com uma conta real, depois as seis; medir orçamento, atraso e volume.
- Compose (`gateway` e `postgres`), README, runbooks, CI.

## 6. Infraestrutura

- Dois serviços: `gateway` e `postgres`. Rede privada; entrada só pelo Cloudflare Tunnel (D0042). PostgreSQL sem porta pública.
- Dockerfile multi-stage, usuário não-root, versões e digests fixos, healthchecks, `restart: unless-stopped`, tempo de parada acima de 70 s.
- Segredos fora do repositório, por variáveis de ambiente ou arquivos (D0043). A chave de criptografia tem recuperação independente.
- O papel de leitura da réplica nunca acessa tokens, credenciais, filas ou payloads brutos.
- CI: format, vet, testes unitários e de integração com `-race`, build, validação do Compose, secret scanning. Sem credenciais externas.

## 7. Decisões pendentes e riscos

| Questão | Tratamento |
|---|---|
| SDK MCP em Go | decidido: SDK oficial (D0053) |
| Estoque no multi-empresa (conta ou grupo) | teste ao vivo; até lá, não somar estoque entre contas |
| Exclusões no Olist, limites dos filtros de atualização, leitura logo após escrita | teste ao vivo; reconciliação segura com tombstones |
| Volume das seis contas e tempo da carga inicial | medir no piloto; carga em duas fases com prioridade |
| Retenção, LGPD, RPO/RTO, storage externo do backup | acordar antes do piloto real |

## 8. Referências

- `docs/olist-api.md`: fatos da API do Olist, com fontes.
- [Olist ERP — aplicativos API V3, permissões e cotas](https://ajuda.olist.com/hubs-e-plataformas-via-api/aplicativos-api-v3-configuracoes-e-utilizacao)
- [PostgreSQL — backup contínuo e PITR](https://www.postgresql.org/docs/current/continuous-archiving.html)
- [PostgreSQL — row-level security](https://www.postgresql.org/docs/current/ddl-rowsecurity.html)
