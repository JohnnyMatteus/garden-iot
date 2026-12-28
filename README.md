# garden-iot

![CI](https://github.com/JohnnyMatteus/garden-iot/actions/workflows/ci.yml/badge.svg)
[![Licença MIT](https://img.shields.io/badge/licen%C3%A7a-MIT-blue.svg)](LICENSE)

Plataforma IoT para cuidar de hortas: sensores medem solo, ar e luz, o sistema calcula quanta água cada canteiro precisa e comanda a rega com regras de segurança. As ações físicas continuam sob controle de uma pessoa.

## Sobre o projeto

Hortas domésticas e pequenos produtores costumam regar no "olhômetro": água demais ou de menos, rega com vento forte ou com chuva a caminho. Sensores baratos existem, mas os dados raramente viram decisões automáticas e seguras.

O garden-iot liga as duas pontas. Um nó ESP32 coleta a telemetria e a envia com certificado próprio. O backend calcula a necessidade de água pela evapotranspiração FAO-56, corrigida pelo sensor de solo, e decide se é seguro regar.

## O que ele faz

- **Coleta telemetria** de umidade do solo, temperatura, umidade do ar, luz e nível de água. Sem rede, o nó guarda as leituras e as envia depois.
- **Calcula a rega** com balanço hídrico por canteiro e previsão do tempo (Open-Meteo).
- **Protege a operação:** adia a rega com vento ou chuva prevista e a bloqueia com risco de geada ou reservatório baixo.
- **Acompanha cada comando** comparando o estado desejado com o que o dispositivo reportou.
- **Isola os dados** de cada cliente no broker e no banco.
- **Mostra a horta como planta baixa,** com a umidade de cada canteiro e as regas em curso.
- **Simula uma frota** inteira, para usar o sistema sem hardware.

## Como funciona

```mermaid
flowchart LR
  N["Nó ESP32"] -- "MQTT 5 + mTLS" --> E["EMQX"]
  S["Simulador<br/>de frota"] -- "MQTT 5 + mTLS" --> E
  V[("Vault PKI")] -. "certificados" .-> E
  E --> B["bridge"]
  B --> K[["Kafka"]]
  K --> P["persistência"]
  P --> T[("TimescaleDB")]
  T --> G["Grafana"]
  T --> A["API"]
  T --> I["irrigação"]
  A -- "comandos" --> E
  I -- "comandos" --> E
  W["Front-end"] --> A
```

1. O nó publica um lote de leituras no EMQX, que aceita só dispositivos com certificado válido.
2. A bridge leva os lotes ao Kafka, e a persistência os converte em grandezas físicas e grava no TimescaleDB.
3. A irrigação lê as medições, calcula o déficit de água e aplica as regras de segurança.
4. Se a rega for aprovada, o comando segue pelo EMQX com prazo de validade, e o sistema espera a confirmação do dispositivo.

## Tecnologias

| Camada | Tecnologias |
| --- | --- |
| Firmware | C, ESP-IDF, ESP32, Wokwi |
| Serviços | Go |
| Mensageria | MQTT 5 (EMQX), Kafka, Protobuf, Schema Registry |
| Dados | TimescaleDB, Grafana |
| Front-end | Vue 3, Vuetify 3, TanStack Query |
| Segurança | Vault PKI, mTLS, JWT, Row-Level Security |

## Como rodar

Você precisa de Docker com Compose v2, Go 1.26, Node.js, `make` e `openssl`.

Suba a infraestrutura e registre três dispositivos de exemplo:

```bash
make up
make seed
```

Rode a API e o front-end, cada um em um terminal:

```bash
make api
```

```bash
make web-dev
```

Gere um token e use-o para entrar em <http://localhost:5173>:

```bash
make token TENANT=demo ROLE=operator
```

Para gerar leituras sem hardware, use o simulador:

```bash
cd tools/fleet-sim
go run ./cmd/fleet-sim -nodes 3 -profiles sunny \
  -ca ../../infra/pki/out/ca.pem \
  -cert ../../infra/pki/out/fleet-sim.pem \
  -key ../../infra/pki/out/fleet-sim.key
```

| Serviço | Endereço |
| --- | --- |
| Front-end | <http://localhost:5173> |
| API | <http://localhost:8090> |
| Grafana | <http://localhost:3000> (`admin` / `dev-only-change-me`) |
| Painel do EMQX | <http://localhost:18083> |

As portas e senhas de desenvolvimento ficam no `.env`, criado a partir do `.env.example`. `make down` para tudo, e `make clean` também apaga os dados e os certificados. `make help` lista os outros comandos.

## Testes

```bash
make lint               # exige buf
make test
make test-integration   # exige make up e make seed
```

## Estrutura

| Diretório | Conteúdo |
| --- | --- |
| `firmware/` | nó sensor em ESP-IDF |
| `services/` | bridge e persistência, API e irrigação |
| `web/` | front-end |
| `tools/fleet-sim` | simulador de frota |
| `contracts/` | Protobuf, contrato MQTT e OpenAPI |
| `infra/` | broker, banco, certificados e painéis |
| `tests/integration` | teste do simulador até o banco |
| `docs/` | documentação |

## Documentação

- [Design doc](docs/design-doc.md): modelo agronômico, mensageria e segurança em detalhe
- [ADRs](docs/adr/README.md): decisões de arquitetura
- [Contrato da API](contracts/openapi/garden-api.yaml) e [contrato MQTT](contracts/mqtt/README.md)
- [Firmware](firmware/README.md): sensores, pinos e simulação

## Limitações

O ambiente incluído é de desenvolvimento, com Vault em modo dev e um único broker Kafka. O firmware cobre o nó sensor e ainda não foi testado em uma horta real.

## Licença

[MIT](LICENSE)
