# garden-iot

![CI](https://github.com/JohnnyMatteus/garden-iot/actions/workflows/ci.yml/badge.svg)

Plataforma IoT de cuidado de plantas e hortas: nós ESP32 medem solo, ar e luz, a nuvem calcula a necessidade de água e comanda válvulas com regras de segurança, sempre com o humano no controle das ações físicas.

## Problema

Hortas domésticas e pequenos produtores regam no "olhômetro": água demais ou de menos, rega com vento forte ou com chuva a caminho, praga percebida tarde. Sensores baratos existem, mas os dados raramente viram decisões automáticas e seguras. O garden-iot coleta a telemetria, mede o que a planta precisa (evapotranspiração FAO-56 corrigida pelo sensor de solo), aciona atuadores com confirmação do dispositivo e alerta quando algo foge do esperado.

## Interface

Front-end em `web/` (Vue 3, Vuetify 3, TanStack Query, zod), identidade "Cota": a horta como planta baixa, com cada canteiro preenchido pelo nível de umidade, hachura no déficit até a faixa ideal e símbolo de válvula com traço de fluxo na rega em curso. Telas: mapa da horta, detalhe do canteiro, regas e comandos (desejado × reportado) e dispositivos.

- `make api` em um terminal e `make web-dev` em outro (Vite em http://localhost:5173, `/api` vai para a API em :8090). O login pede um token: `make token TENANT=demo ROLE=operator`.
- No compose, o serviço `web` (profile `core`) serve o build por nginx em http://localhost:8088 e repassa `/api` para `WEB_API_UPSTREAM` (padrão: a API no host).

## Arquitetura

```mermaid
flowchart LR
  N["Nó ESP32<br/>(firmware C)"] -- "MQTTS + mTLS" --> E["EMQX<br/>ACL por CN"]
  V[("Vault PKI")] -. "CA, CRL" .-> E
  E --> B["bridge (Go)"]
  B --> K[["Kafka<br/>telemetria.bruta.v1"]]
  K --> P["persistência"]
  P --> T[("TimescaleDB<br/>RLS por tenant")]
  T --> G["Grafana"]
  T --> A["API (Go)<br/>REST + SSE + JWT"]
  A -- "cmd MQTT 5" --> E
  T --> I["irrigation (Go)<br/>FAO-56 + segurança"]
  I -- "cmd MQTT 5" --> E
  W["Web"] --> A
```

Detalhes e fluxos: [design doc](docs/design-doc.md).

## Layout

| Diretório | Conteúdo |
| --- | --- |
| `firmware/` | ESP-IDF em C, nó sensor |
| `services/bridge` | Go, MQTT para Kafka (`cmd/bridge`) e Kafka para TimescaleDB (`cmd/persist`) |
| `services/api` | Go, REST, SSE e comandos |
| `services/irrigation` | Go, balanço hídrico FAO-56, regras de segurança e saga da rega; roteiros dos núcleos em `docs/roteiros/` |
| `tools/fleet-sim` | simulador de frota em Go |
| `contracts/` | Protobuf (`buf`), contrato MQTT e OpenAPI |
| `infra/` | EMQX, Vault, Kafka, TimescaleDB, Grafana |
| `web/` | front-end em Vue 3 |
| `tests/integration` | teste ponta a ponta do simulador ao banco |
| `docs/` | design doc, ADRs e roteiros |

## Como rodar

Requisitos: Docker com Compose v2, Go 1.26, `make`, `openssl`. Para os contratos: `buf` e `protoc-gen-go`.

```bash
cp .env.example .env     # valores de desenvolvimento
make up                  # Vault, EMQX, Kafka, Schema Registry, TimescaleDB, Grafana
make seed                # provisiona 3 nós do tenant "demo" (certificados em infra/pki/out/devices)
make ps
```

Serviços (portas configuráveis no `.env`): Grafana `localhost:3000` (admin / `dev-only-change-me`), EMQX dashboard `localhost:18083`, Schema Registry `localhost:8081`, MQTTS `localhost:8883`. Kafka UI: `make up PROFILES="--profile core --profile tools"`.

Provisionar um nó: `make provision TENANT=acme HORTA=horta-1 NO=n1`. Revogar: `infra/vault/provision.sh --revoke acme horta-1 n1`.

Parar: `make down`; apagar volumes e certificados: `make clean`.

## Como testar

```bash
make lint                 # compose, buf lint, go vet
make test                 # testes unitários Go
make test-integration     # ACL do broker, revogação e RLS (exige make up e make seed)
make contracts-breaking   # compatibilidade do Protobuf contra a main
```

O CI (`.github/workflows/ci.yml`, workflow `CI`) roda um job por área via paths-filter: contratos (`buf lint`, `buf breaking`, código gerado em dia), firmware (build ESP-IDF fixado), bridge, irrigação, simulador, API e infra (compose, shellcheck, stack real com testes de ACL e RLS). O job `ci-ok` agrega o resultado.

## Decisões principais

[ADRs](docs/adr/README.md): MQTT 5 na borda e Kafka no backend (0001), Protobuf com Schema Registry BACKWARD (0002), gêmeo digital (0003), intertravamentos no firmware (0004), FAO-56 corrigida pelo sensor (0005), agente sem acesso a atuadores (0006), ACL por versão de firmware (0007), Wokwi e simulador (0008), identidade no CN e revogação por CRL (0009), RLS por tenant (0010), persistência como segundo binário da bridge (0011), API como fronteira (0012), confirmação de entrega da telemetria (0013).

## Segurança

mTLS obrigatório (não há listener em texto claro), um certificado por nó, ACL por CN, chave privada gerada fora do Vault, revogação por CRL, RLS por tenant, nada de segredo real no repositório (somente `dev-only-change-me` em exemplos).

## Trade-offs e limitações

- Vault em modo dev (dados em memória): a CA é recriada a cada `make clean`; produção exige Vault com storage e unseal.
- Revogação vale no próximo refresh da CRL (1 minuto no ambiente local).
- Kafka de um broker, sem réplica.
- O EMQX guarda a sessão em memória: telemetria aceita e ainda não lida pela bridge se perde se o broker reiniciar (ADR 0013).
- A RLS impede a compressão nativa do TimescaleDB.
- O balanço mostrado no front é o observado (umidade medida e rega aplicada), não o déficit FAO-56 calculado pela irrigação.
- No Wokwi o firmware roda sem TLS, contra um broker público de teste; o mTLS é exercitado pelo simulador de frota.

## Contribuição

Tarefas, bugs e decisões em aberto ficam nas [issues](https://github.com/JohnnyMatteus/garden-iot/issues), organizadas por marco.

## Licença

[MIT](LICENSE).
