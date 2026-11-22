# Runbook: backup e restauração

**Não ensaiado.** Os comandos abaixo seguem a documentação das ferramentas e o que os manifests e o compose definem, mas nenhum
backup foi feito nem restaurado a partir deles. RPO e RTO alvo não foram definidos: o autor precisa fixá-los. Faça um ensaio de
restauração antes de confiar nisto.

## O que guardar

| Componente | Onde está o estado | Perda significa |
| --- | --- | --- |
| TimescaleDB | volume do Postgres | leituras, catálogo, usuários, decisões, comandos, alertas, propostas |
| EMQX | volume `/opt/emqx/data` (mnesia e RocksDB das sessões duráveis) | a sessão da bridge e as mensagens enfileiradas para ela; mensagens retained |
| Vault | armazenamento do Vault (produção) | a CA e as chaves de emissão: sem elas, nenhum certificado novo |
| Kafka e Schema Registry | volume do Kafka (`_schemas` no próprio Kafka) | telemetria dos últimos 7 dias; schemas |
| Chaves dos dispositivos | só no aparelho | não há cópia: nasce no provisionamento |

## TimescaleDB

Backup lógico (consistente, simples; cresce com o volume de telemetria):

```bash
pg_dumpall --globals-only -h <host> -U garden_owner > globals.sql   # papéis, inclusive tenant_<id> e svc_* (têm senha)
pg_dump -Fc -h <host> -U garden_owner garden > garden.dump
```

Restauração em um Postgres/TimescaleDB **da mesma versão** (a do compose é `timescale/timescaledb:2.17.2-pg16`):

```bash
psql -h <host> -U postgres -f globals.sql
createdb -h <host> -U postgres -O garden_owner garden
psql -h <host> -U postgres garden -c "CREATE EXTENSION IF NOT EXISTS timescaledb; SELECT timescaledb_pre_restore();"
pg_restore -h <host> -U postgres -d garden --no-owner --role=garden_owner garden.dump
psql -h <host> -U postgres garden -c "SELECT timescaledb_post_restore();"
```

As políticas de RLS fazem parte do dump. Depois de restaurar, rode `infra/timescaledb/tests/rls_test.sh` para confirmar o isolamento
por tenant. Para RPO menor que o intervalo do dump, use arquivamento de WAL (pgBackRest ou o do serviço gerenciado); não configurado.

O que o Kafka cobre: a telemetria dos últimos 7 dias pode ser reprocessada pelo `persist` (idempotente por chave natural) depois de
restaurar um dump mais antigo; o que for mais velho que isso e posterior ao dump se perde.

## EMQX (sessão durável da bridge)

O `builtin_local` guarda tudo em RocksDB local (ADR 0013): **não copie o diretório com o EMQX rodando.** Opções:

1. Desligue de forma limpa (`kubectl scale statefulset emqx --replicas=0`; o `terminationGracePeriodSeconds` de 60 s dá tempo de
   descarregar o buffer de escrita), faça o snapshot do PersistentVolume e religue.
2. Snapshot de volume do provedor com o EMQX parado; não verifiquei consistência de snapshot com o broker ligado.

Restauração: volume restaurado, **mesmo nome de nó** (`emqx@127.0.0.1` no `emqx.conf`) e mesmo `emqx.conf`. Sem o volume, o EMQX sobe
vazio: a bridge recria a sessão ao conectar (Session Expiry 168 h) e assina de novo, mas o que estava enfileirado e ainda não lido
se perdeu, e as publicações recebidas com PUBACK 0x10 enquanto não havia sessão não voltam. Se o broker ficou fora e o nó ainda guarda o lote
no buffer em flash, ele é reenviado no próximo ciclo (at-least-once, deduplicado por sequência).

## Vault

O modo dev do compose não persiste nada. Em produção, use armazenamento integrado (Raft) e guarde chaves de unseal fora do cluster:

```bash
vault operator raft snapshot save vault.snap        # backup
vault operator raft snapshot restore vault.snap     # restauração (cluster inicializado e destravado)
```

Perder a CA significa reemitir todos os certificados (ver `revogacao-de-certificado.md`, seção de comprometimento da CA).

## Kafka e Schema Registry

Um broker, fator de replicação 1, retenção por tópico (7 dias a 90 dias): não há backup além do volume. Os schemas ficam no tópico
`_schemas`; se o volume se perder, `infra/kafka/init-schemas.sh` os registra de novo a partir de `contracts/proto` (idempotente).
Os tópicos são recriados por `infra/kafka/init-topics.sh`.

## Verificação depois de restaurar

1. `SELECT count(*) FROM telemetry.reading` por tenant e o instante mais recente.
2. API: `GET /healthz`, login e uma leitura de horta; confira o isolamento (`rls_test.sh`).
3. EMQX: `emqx ctl status`, `emqx ctl clients list` mostra a bridge e os nós voltando.
4. Bridge, persist e streams saudáveis (`/healthz`) e sem acúmulo de lag.
