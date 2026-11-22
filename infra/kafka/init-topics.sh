#!/bin/sh
# Cria os tópicos do M1 (retenção do design doc, seção 5.2). Idempotente.
set -eu

BOOTSTRAP="${KAFKA_BOOTSTRAP:?}"
KT=/opt/kafka/bin/kafka-topics.sh

# nome:retenção em ms (um argumento por tópico)
# bruta 7 d, normalizada 30 d, agregada 1m 90 d, anomalias 30 d, DLQ 14 d (design doc, seção 5.2)
set -- "telemetria.bruta.v1:604800000" "telemetria.normalizada.v1:2592000000" "telemetria.agregada.1m.v1:7776000000" \
  "telemetria.anomalias.v1:2592000000" "dlq.telemetria.bruta.v1:1209600000"
for entry in "$@"; do
  name="${entry%%:*}"
  retention="${entry##*:}"
  "$KT" --bootstrap-server "$BOOTSTRAP" --create --if-not-exists \
    --topic "$name" --partitions 3 --replication-factor 1 \
    --config "retention.ms=$retention"
done
