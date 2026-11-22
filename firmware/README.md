# Firmware do nó sensor

ESP32 com ESP-IDF (C). Ciclo: acorda, lê solo, ar, luz e nível de água, publica um lote JSON por
MQTT 5 (QoS 1, mTLS) e volta ao deep sleep. Sem rede, o lote vai para uma fila em flash e sai
na próxima conexão, com a sequência e o timestamp originais. Formato do payload:
[docs/payload-v1.md](docs/payload-v1.md) (implementa `contracts/mqtt/README.md`).

## Estrutura

| Caminho | O quê |
| --- | --- |
| `components/garden_core/` | lógica pura (payload, fila offline, mediana); testável no host |
| `main/` | ciclo do nó e drivers: sensores, Wi-Fi/SNTP, MQTT, certificados, NVS, deep sleep |
| `test/host/` | testes unitários (Unity) que rodam no PC, sem ESP-IDF |
| `test/golden/v1/` | payloads de referência, compartilhados com o tradutor Go |
| `partitions.csv` | `devcert` (certificados do dispositivo) e `offbuf` (fila offline) |
| `diagram.json`, `wokwi.toml` | simulação no Wokwi |

## Comandos

ESP-IDF não é instalado na máquina; o build usa a imagem oficial em versão fixada (a mesma do CI).

```bash
make -C firmware test    # testes unitários no host (gcc + cmake)
make -C firmware build   # build do firmware em Docker (espressif/idf:v5.4.1), alvo esp32
make -C firmware wokwi   # build com sdkconfig.defaults.wokwi, para simulação
```

## Segurança e credenciais

- Nenhuma senha ou chave privada está no código ou na imagem. CA, certificado e chave do nó ficam
  na partição `devcert`, gravados no provisionamento (M1-05). Sem certificado o nó se recusa a
  conectar, a menos que `CONFIG_GARDEN_ALLOW_INSECURE_MQTT=y`, ligado só em
  `sdkconfig.defaults.wokwi`.
- Wokwi: o simulador não faz o provisionamento de PKI, então a simulação roda sem TLS contra um
  broker público de teste. A validação de mTLS fica no ambiente local (M1-06) e no simulador de
  frota. Isso é uma simplificação consciente.
- Wi-Fi: a senha em `CONFIG_GARDEN_WIFI_PASSWORD` serve só para desenvolvimento; em campo ela virá
  do provisionamento.

## Sensores

| Grandeza | Simulação (Wokwi) | Hardware de referência |
| --- | --- | --- |
| Solo | potenciômetro no GPIO34 (ADC1) | capacitivo, mesmo pino |
| Temperatura e umidade do ar | DHT22 no GPIO4 | SHT31 ou BME280 (I²C), driver no M6 |
| Luz | BH1750 em I²C (21/22) | BH1750 |
| Nível de água | chave no GPIO27 | boia |

Vento, chuva e vazão ficam para o nó de vento e chuva (ver README das issues).

## Robustez

- Fila offline: 32 setores de 4 KiB, 8 slots de 512 B. Cheia, apaga o setor mais antigo e o
  contador `dropped` segue no lote seguinte. Capacidade útil de 248 a 256 lotes.
- Sequência persistida no NVS antes de publicar e conferida contra a fila ao subir.
- Watchdog de tarefa (`CONFIG_GARDEN_WDT_TIMEOUT_S`) com pânico e reinício; as esperas de rede
  realimentam o watchdog.
- OTA assinado com rollback não faz parte do M1.

## Nó atuador (M4)

`CONFIG_GARDEN_NODE_ACTUATOR=y` troca o app do nó sensor pelo `main/actuator_node.c`: sempre ligado, assina
`.../cmd`, responde em `.../cmd/resposta` e publica `.../estado` (retained) a cada mudança e a cada 30 s, no contrato de
`contracts/mqtt/README.md`. A decisão de abrir é do intertravamento `components/garden_core/valve_guard.c` (puro, com testes
de host em `test/host/test_valve_guard.c`), nunca do comando:

| Regra | Valor padrão (Kconfig) |
| --- | --- |
| Tempo máximo de válvula aberta, contado desde a abertura (um novo pedido não o estende) | `GARDEN_VALVE_MAX_OPEN_S` = 1800 s |
| Perdeu a conexão MQTT durante a rega: fecha tudo | `GARDEN_LINK_LOSS_CLOSE_S` = 120 s |
| Reservatório vazio: recusa abrir e fecha se esvaziar com a válvula aberta; só conta como cheio com 3 leituras seguidas com água | sensor de nível em `GARDEN_WATER_GPIO` (1 = há água), com pull-down interno; GPIO 34-39 não têm pull interno e o build exige resistor externo para o terra (`GARDEN_WATER_EXTERNAL_PULLDOWN`) |
| Comando expirado, sem relógio confiável (SNTP), com duração 0 ou com validade além de `GARDEN_CMD_MAX_TTL_S` (120 s) | recusado (`accepted: false`); `close_valve` é sempre aceito |
| Depois de fechar por tempo, descanso antes de aceitar nova abertura (o teto não se renova com id novo) | `GARDEN_VALVE_REST_S` = 300 s |
| Mesmo id de comando de novo | reconfirmado com o mesmo resultado, sem executar |
| Partida | saídas desligadas antes da rede: válvula fechada |

O firmware do atuador não usa trava entre as tarefas: o handler MQTT só enfileira o comando, a tarefa de segurança é dona do intertravamento e dos relés e nunca chama o cliente MQTT, e uma tarefa separada publica (o `esp_mqtt_task` segura o `MQTT_API_LOCK` ao despachar eventos e `esp_mqtt_client_publish` pega o mesmo lock; uma trava nossa na frente dos dois inverteria a ordem e travaria o intertravamento). O parser do comando é estrito (objeto plano, sem aninhamento, sem chave repetida).

**Atenção, nó sensor (não alterado):** `sensors.c` configura o sensor de nível com pull-UP e 1 = há água, então fio solto lê "há água". Corrigir muda a fiação de um nó existente; ver o relatório do autor.

Os valores são uma proposta para o autor revisar (o ADR 0004 não os fixa; o teto de 1800 s casa com o `CHECK` do
banco e com o limite da API). **Não compilado nem rodado em placa neste ambiente:** só o `valve_guard` foi testado
(no host). O `actuator_node.c`, a ordem de acionamento da bomba e o estado dos pinos durante o reset precisam do
build em Docker e de bancada. Wokwi não tem diagrama do atuador.
