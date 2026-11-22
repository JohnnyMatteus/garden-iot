# Manifests de produção (kustomize)

**Nada aqui foi aplicado nem validado contra um cluster.** Esta máquina não tem `kubectl` nem `kustomize`; só confirmei que os
YAML são sintaticamente válidos. Revise antes de qualquer uso e valide com `kubectl kustomize deploy/k8s | kubectl apply --dry-run=server -f -`.

## O que há

| Arquivo | Conteúdo |
| --- | --- |
| `apps.yaml` | namespace (Pod Security `restricted`) e Deployments e Services de `api` (2 réplicas), `bridge`, `persist`, `streams`, `irrigation` e `web` (2 réplicas) |
| `emqx.yaml` | EMQX 5.8.6 em StatefulSet de um nó com volume de 10 GiB, mais o Service interno e o LoadBalancer TCP dos dispositivos |
| `network-policies.yaml` | negar tudo por padrão e liberar só o necessário |
| `pdb.yaml` | PodDisruptionBudget de `api` e `web` |

Regras que os manifests protegem:

- **Bridge, streams e irrigação com uma instância e `Recreate`.** A bridge usa um client id fixo e a sessão durável do EMQX
  (ADR 0013); duas instâncias se derrubam. Os streams guardam janelas em memória (ADR 0014); duas irrigações regariam o mesmo
  canteiro duas vezes. `api`, `web` e `persist` poderiam escalar (o `persist` é idempotente), mas só a `api` e o `web` estão
  com 2 réplicas.
- **EMQX de um nó, um disco.** O nome do nó (`emqx@127.0.0.1` no `emqx.conf`) e o volume `/opt/emqx/data` guardam a sessão da
  bridge. Perder o volume perde o que estava enfileirado; ver `docs/runbooks/backup-e-restauracao.md`.
- Contêineres sem root, sistema de arquivos só leitura, sem capabilities, `seccomp` padrão e sem token de ServiceAccount.

## O que não está (e vem de fora)

- **Kafka, Schema Registry, TimescaleDB e Vault.** Use serviços gerenciados ou os charts oficiais; os Deployments só esperam os
  nomes `kafka:9092`, `schema-registry:8081`, `timescaledb:5432` (ajuste os `NetworkPolicy` se forem outros).
  O Vault de produção precisa de armazenamento persistente e unseal (o do `docker-compose.yml` é modo dev, em memória).
- **Segredos** (não versionados; crie fora do repositório, por exemplo com um operador de segredos):
  - `garden-api`: `database-url` (papel `svc_api`), `jwt-secret` (32+ caracteres), `anthropic-api-key` (opcional; sem ela o assistente de IA fica desligado)
  - `garden-persist`: `database-url` (`svc_telemetry_writer`); `garden-irrigation`: `database-url` (`svc_irrigation`)
  - `emqx`: `dashboard-password`
  - `emqx-tls`: `ca.pem`, `emqx.pem`, `emqx.key`
  - `bridge-mtls` e `irrigation-mtls`: `ca.pem`, `tls.crt`, `tls.key` (CN `svc:bridge`, `svc:irrigation`)
  - `garden-api-mtls`: `ca.pem`, `api.pem`, `api.key` (CN `svc:api`; o binário lê esses nomes)
- **ConfigMap do EMQX**: `kubectl -n garden-iot create configmap emqx-config --from-file=infra/emqx/emqx.conf --from-file=infra/emqx/acl.conf`.
  O `emqx.conf` do repositório tem o cookie de desenvolvimento e o endereço da CRL do Vault local; troque antes de usar.
- **Imagens**: os `REGISTRY/...:TAG` são placeholders; nenhuma imagem foi publicada.
- **Ingress/TLS do front**: o `web` serve HTTP em 8080 dentro do cluster; falta o Ingress com certificado.
- **Migrações do banco**: os SQL em `infra/timescaledb/init/` só rodam na criação do volume. Em produção é preciso uma ferramenta de
  migração (a escolher pelo autor); o repositório ainda não tem.
