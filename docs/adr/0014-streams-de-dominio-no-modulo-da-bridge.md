# 0014. Streams de domínio: normalizada, agregada de 1 minuto e anomalias

- **Status:** Proposto
- **Data:** 2026-11-22
- **Id no design doc:** seção 5.2 (tópicos `telemetria.normalizada.v1`, `telemetria.agregada.1m.v1`) e 5.2/11 (anomalias)

## Contexto

O design doc prevê, além da telemetria bruta, os tópicos normalizado e agregado de 1 minuto e a detecção de anomalia
(EWMA com z-score; sensor travado quando a variância fica zero por horas). Nada os produzia. A conversão de payload
vive em `services/bridge/internal` (ADR 0011), e o `internal` do Go impede outro módulo de importá-la.

## Decisão

Um terceiro binário do módulo da bridge, `cmd/streams`, lê `telemetria.bruta.v1`, converte com o mesmo
`DevicePayloadTranslator` da persistência e publica:

| Tópico | Chave | Conteúdo | Retenção |
| --- | --- | --- | --- |
| `telemetria.normalizada.v1` | `node_id` | uma `LeituraNormalizada` por leitura | 30 dias |
| `telemetria.agregada.1m.v1` | tenant/nó/sensor/grandeza | `Agregado1m` (contagem, mínimo, máximo, média, desvio) por janela de tempo de evento | 90 dias |
| `telemetria.anomalias.v1` | tenant/nó/sensor/grandeza | `AnomaliaDetectada` (travado ou desvio) | 30 dias |

Contratos em `contracts/proto/telemetria/{normalizada,agregada,anomalia}/v1`, BACKWARD no Schema Registry. A regra
(janelas, tolerância a atraso, detector) fica em `internal/streams`, sem Kafka. O `contracts-gen` roda com `buf` e
`protoc-gen-go` v1.36.5 fixados em `tools/codegen` (`go tool`), a mesma versão do CI.

- Janela: 1 minuto alinhado em UTC, por tempo do evento (`read_at`), fecha quando o relógio de eventos passa do fim mais
  `STREAMS_WINDOW_GRACE` (30 s) ou, para séries quietas, quando o relógio de parede passa disso (`Flush`). Leitura que
  chega depois do fechamento não reabre a janela: é contada em `streams_late_readings_total`.
- Anomalia: sensor travado = média da janela idêntica por 3 h; desvio = z-score da média da janela contra EWMA (alfa 0,1;
  limite 4; só depois de 30 janelas). Cada episódio dispara uma vez. Grandezas booleanas ficam fora.
- Lote que a ACL não converte é só contado aqui: a persistência já o manda para a DLQ do mesmo tópico, e repetir duplicaria.

## Garantias e limites

- As leituras normalizadas são at-least-once: o offset só é confirmado depois de publicadas (reprocesso repete mensagens).
- O estado das janelas está em memória. Depois de um reinício a janela em curso pode sair parcial (`count` menor); o
  consumidor fica com a última mensagem de cada (chave, `window_start`). Para exatidão seria preciso reconstruir o estado
  do tópico normalizado ou usar um processador com state store.
- Falha ao publicar agregados ou anomalias não repete o lote (contaria a leitura duas vezes): o pendente sai na rodada seguinte.
- A chave do normalizado é o nó, não o canteiro: o mapeamento nó para canteiro está no banco (contexto Cultivo).
- Não existem ainda os streams de decisões (`irrigacao.decisoes.v1`, compactado) e de comandos (`comandos.v1`) do design doc;
  as decisões estão em `garden.irrigation_decision` e os comandos em `garden.command`.

## Alternativas consideradas

- Kafka Streams ou ksqlDB: state store e exatidão, mas JVM e outra operação; o resto do backend é Go.
- Agregar no TimescaleDB (continuous aggregates): a RLS por tenant impede a compressão e complica os agregados (ADR 0010).
