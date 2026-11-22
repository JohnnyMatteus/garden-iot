#pragma once

/*
 * Política de reenvio do cliente MQTT do nó (ADR 0013). Vive no componente puro para ser verificada no host.
 *
 * O esp-mqtt (ESP-IDF 5.4.1, commit cac1552) reenvia um QoS 1 já transmitido e sem PUBACK por dois caminhos,
 * ambos com o flag DUP (mqtt_resend_queued): a cada message_retransmit_timeout (padrão 1 s) e depois de uma
 * reconexão automática. Uma retransmissão com DUP não é uma publicação nova: o lote só é confirmado pela
 * aplicação quando o PUBACK chega, e o broker pode tratar DUP de forma diferente da original. Para o nó nunca
 * depender disso, a tentativa não pode ser reenviada pelo cliente: o timeout de retransmissão fica acima do
 * tempo que o firmware espera o PUBACK, e não há reconexão automática dentro do ciclo. Falhou: o lote continua na
 * fila em flash e sai como publicação nova no próximo ciclo (at-least-once; o servidor deduplica por sequência).
 */

#include <stdbool.h>

#define GARDEN_MQTT_ACK_TIMEOUT_MS 10000
#define GARDEN_MQTT_RETRANSMIT_TIMEOUT_MS (3 * GARDEN_MQTT_ACK_TIMEOUT_MS)
#define GARDEN_MQTT_DISABLE_AUTO_RECONNECT true

_Static_assert(GARDEN_MQTT_RETRANSMIT_TIMEOUT_MS > GARDEN_MQTT_ACK_TIMEOUT_MS,
               "o cliente retransmitiria com DUP antes de o firmware desistir de esperar o PUBACK");

/* Verdadeiro se o cliente pode reenviar (com DUP) uma publicação dentro da janela em que o firmware ainda espera o PUBACK. */
static inline bool mqtt_policy_may_retransmit_while_waiting(void)
{
    return GARDEN_MQTT_RETRANSMIT_TIMEOUT_MS <= GARDEN_MQTT_ACK_TIMEOUT_MS;
}
