/*
 * Nó atuador (design doc 4.2, ADR 0004): válvula solenoide normalmente fechada e bomba, sempre ligado.
 *
 * A API e a irrigação só enviam comandos; quem decide abrir é este firmware, pelo intertravamento puro
 * de garden_core/valve_guard (testado no host). Ele vale sem nuvem: tempo máximo de válvula aberta,
 * reservatório vazio e perda de conexão durante a rega fecham tudo, e na partida a válvula começa fechada.
 *
 * Fluxo do comando: assina .../cmd (QoS 1), valida e aplica com vg_handle, responde em .../cmd/resposta
 * com o mesmo id (o contrato aceita o id no corpo) e publica o estado real (retained) a cada mudança e a cada 30 s.
 */
#include <stdio.h>
#include <string.h>

#include "cert_store.h"
#include "config.h"
#include "driver/gpio.h"
#include "esp_log.h"
#include "esp_system.h"
#include "esp_task_wdt.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/semphr.h"
#include "mqtt_client.h"
#include "net.h"
#include "nvs_flash.h"
#include "sdkconfig.h"
#include "valve_guard.h"

#define TAG "atuador"
#define WIFI_TIMEOUT_MS 20000
#define SNTP_TIMEOUT_MS 10000
#define STATE_PERIOD_S 30
/* Sem conexão por tanto tempo, reinicia o nó (a válvula já foi fechada pelo intertravamento). */
#define RESTART_AFTER_LINK_DOWN_S 600

#define RELAY_ON (CONFIG_GARDEN_RELAY_ACTIVE_HIGH ? 1 : 0)
#define RELAY_OFF (CONFIG_GARDEN_RELAY_ACTIVE_HIGH ? 0 : 1)

static esp_mqtt_client_handle_t client;
static SemaphoreHandle_t lock;
static vg_t guard;
static volatile bool link_up;
static volatile uint32_t flow_pulses;

static uint32_t mono_s(void)
{
    return (uint32_t)(esp_timer_get_time() / 1000000LL);
}

static void IRAM_ATTR on_flow_pulse(void *arg)
{
    (void)arg;
    flow_pulses++;
}

static void drive_outputs(bool open)
{
    /* Fecha a bomba antes da válvula e abre a válvula antes da bomba: a bomba nunca roda contra válvula fechada. */
    if (open) {
        gpio_set_level(CONFIG_GARDEN_VALVE_GPIO, RELAY_ON);
        gpio_set_level(CONFIG_GARDEN_PUMP_GPIO, RELAY_ON);
    } else {
        gpio_set_level(CONFIG_GARDEN_PUMP_GPIO, RELAY_OFF);
        gpio_set_level(CONFIG_GARDEN_VALVE_GPIO, RELAY_OFF);
    }
}

static void init_gpio(void)
{
    /* Saídas nascem desligadas: válvula fechada. O nível é escrito antes de o pino virar saída. */
    gpio_set_level(CONFIG_GARDEN_VALVE_GPIO, RELAY_OFF);
    gpio_set_level(CONFIG_GARDEN_PUMP_GPIO, RELAY_OFF);
    gpio_config_t out = {.pin_bit_mask = (1ULL << CONFIG_GARDEN_VALVE_GPIO) | (1ULL << CONFIG_GARDEN_PUMP_GPIO),
                         .mode = GPIO_MODE_OUTPUT};
    ESP_ERROR_CHECK(gpio_config(&out));
    drive_outputs(false);

    gpio_config_t in = {.pin_bit_mask = 1ULL << CONFIG_GARDEN_WATER_GPIO, .mode = GPIO_MODE_INPUT};
    ESP_ERROR_CHECK(gpio_config(&in));

    gpio_config_t flow = {.pin_bit_mask = 1ULL << CONFIG_GARDEN_FLOW_GPIO,
                          .mode = GPIO_MODE_INPUT,
                          .pull_up_en = GPIO_PULLUP_ENABLE,
                          .intr_type = GPIO_INTR_POSEDGE};
    ESP_ERROR_CHECK(gpio_config(&flow));
    ESP_ERROR_CHECK(gpio_install_isr_service(0));
    ESP_ERROR_CHECK(gpio_isr_handler_add(CONFIG_GARDEN_FLOW_GPIO, on_flow_pulse, NULL));
}

static vg_inputs_t read_inputs(void)
{
    /* Sensor de nível com 1 = há água (mesma convenção do nó sensor). Leitura ruim conta como vazio via fio solto. */
    vg_inputs_t in = {.reservoir_ok = gpio_get_level(CONFIG_GARDEN_WATER_GPIO) == 1, .link_up = link_up};
    return in;
}

static void publish_state(float flow_lpm, bool have_flow)
{
    char buf[96];
    long long now = net_now_utc();
    int n;
    if (have_flow) {
        n = snprintf(buf, sizeof buf, "{\"valve\":\"%s\",\"flow_lpm\":%.2f,\"ts\":%lld}", vg_is_open(&guard) ? "open" : "closed",
                     (double)flow_lpm, now);
    } else {
        n = snprintf(buf, sizeof buf, "{\"valve\":\"%s\",\"ts\":%lld}", vg_is_open(&guard) ? "open" : "closed", now);
    }
    if (n > 0 && n < (int)sizeof buf && client != NULL) {
        esp_mqtt_client_publish(client, TOPIC_STATE, buf, n, 1, 1);
    }
}

static void respond(const char *id, bool accepted)
{
    char buf[96];
    int n = snprintf(buf, sizeof buf, "{\"id\":\"%s\",\"accepted\":%s}", id, accepted ? "true" : "false");
    if (n > 0 && n < (int)sizeof buf) {
        esp_mqtt_client_publish(client, TOPIC_CMD_RESPONSE, buf, n, 1, 0);
    }
}

static void handle_command(const char *data, int len)
{
    vg_cmd_t cmd;
    if (!vg_parse_command(data, (size_t)len, &cmd)) {
        ESP_LOGW(TAG, "comando ilegível descartado");
        return;
    }
    xSemaphoreTake(lock, portMAX_DELAY);
    bool replayed = false;
    vg_verdict_t v = vg_handle(&guard, &cmd, read_inputs(), mono_s(), net_now_utc(), &replayed);
    if (!replayed) {
        drive_outputs(vg_is_open(&guard));
    }
    ESP_LOGI(TAG, "comando %s: veredito %d%s", cmd.id, (int)v, replayed ? " (reenvio, reconfirmado)" : "");
    respond(cmd.id, v == VG_ACCEPTED);
    publish_state(0, false);
    xSemaphoreGive(lock);
}

static void on_mqtt(void *arg, esp_event_base_t base, int32_t id, void *data)
{
    (void)arg;
    (void)base;
    esp_mqtt_event_handle_t ev = data;
    switch ((esp_mqtt_event_id_t)id) {
    case MQTT_EVENT_CONNECTED:
        link_up = true;
        esp_mqtt_client_subscribe(client, TOPIC_CMD, 1);
        break;
    case MQTT_EVENT_DISCONNECTED:
        link_up = false;
        break;
    case MQTT_EVENT_DATA:
        /* Comando cabe num pacote; fragmentado é descartado em vez de interpretado pela metade. */
        if (ev->current_data_offset == 0 && ev->data_len == ev->total_data_len) {
            handle_command(ev->data, ev->data_len);
        }
        break;
    default:
        break;
    }
}

static bool start_mqtt(void)
{
    device_certs_t certs;
    bool have_certs = cert_store_load(&certs) == ESP_OK;
#ifndef CONFIG_GARDEN_ALLOW_INSECURE_MQTT
    if (!have_certs) {
        ESP_LOGE(TAG, "nó sem certificado de dispositivo; mTLS é obrigatório");
        return false;
    }
#endif
    esp_mqtt_client_config_t cfg = {
        .broker.address.uri = CONFIG_GARDEN_MQTT_URI,
        .credentials.client_id = CONFIG_GARDEN_TENANT "/" CONFIG_GARDEN_HORTA "/" CONFIG_GARDEN_NODE_ID,
        .session.protocol_ver = MQTT_PROTOCOL_V_5,
        .session.last_will = {.topic = TOPIC_LWT, .msg = "{\"online\":false}", .qos = 1, .retain = 0},
    };
    if (have_certs) {
        cfg.broker.verification.certificate = certs.ca;
        cfg.credentials.authentication.certificate = certs.cert;
        cfg.credentials.authentication.key = certs.key;
    }
    client = esp_mqtt_client_init(&cfg);
    if (client == NULL) {
        return false;
    }
    esp_mqtt_client_register_event(client, ESP_EVENT_ANY_ID, on_mqtt, NULL);
    return esp_mqtt_client_start(client) == ESP_OK;
}

static void init_watchdog(void)
{
    const esp_task_wdt_config_t cfg = {.timeout_ms = CONFIG_GARDEN_WDT_TIMEOUT_S * 1000, .idle_core_mask = 0, .trigger_panic = true};
    ESP_ERROR_CHECK(esp_task_wdt_init(&cfg));
    ESP_ERROR_CHECK(esp_task_wdt_add(NULL));
}

void app_main(void)
{
    /* Primeiro as saídas, antes de qualquer rede: o nó nunca liga com a válvula aberta. */
    lock = xSemaphoreCreateMutex();
    vg_init(&guard, (vg_config_t){.max_open_s = CONFIG_GARDEN_VALVE_MAX_OPEN_S, .link_loss_close_s = CONFIG_GARDEN_LINK_LOSS_CLOSE_S});
    init_gpio();

    esp_err_t err = nvs_flash_init();
    if (err == ESP_ERR_NVS_NO_FREE_PAGES || err == ESP_ERR_NVS_NEW_VERSION_FOUND) {
        ESP_ERROR_CHECK(nvs_flash_erase());
        err = nvs_flash_init();
    }
    ESP_ERROR_CHECK(err);
    init_watchdog();

    if (net_connect(WIFI_TIMEOUT_MS)) {
        net_sync_time(SNTP_TIMEOUT_MS);
    }
    if (!start_mqtt()) {
        ESP_LOGE(TAG, "MQTT não iniciou; o nó segue com a válvula fechada e tenta de novo reiniciando");
    }

    uint32_t last_state = 0;
    uint32_t link_down_since = mono_s();
    uint32_t last_flow_tick = mono_s();
    uint32_t last_pulses = 0;
    for (;;) {
        vTaskDelay(pdMS_TO_TICKS(1000));
        esp_task_wdt_reset();
        uint32_t now = mono_s();

        xSemaphoreTake(lock, portMAX_DELAY);
        vg_close_reason_t why = vg_tick(&guard, read_inputs(), now);
        if (why != VG_KEEP) {
            drive_outputs(false);
            ESP_LOGW(TAG, "intertravamento fechou a válvula (motivo %d)", (int)why);
        }

        uint32_t pulses = flow_pulses;
        uint32_t dt = now - last_flow_tick;
        float flow_lpm = 0;
        bool have_flow = dt > 0;
        if (have_flow) {
            flow_lpm = ((float)(pulses - last_pulses) / (float)CONFIG_GARDEN_FLOW_PULSES_PER_LITER) * 60.0f / (float)dt;
        }
        last_pulses = pulses;
        last_flow_tick = now;

        if (why != VG_KEEP || now - last_state >= STATE_PERIOD_S) {
            publish_state(flow_lpm, have_flow);
            last_state = now;
        }
        xSemaphoreGive(lock);

        if (link_up) {
            link_down_since = now;
        } else if (now - link_down_since > RESTART_AFTER_LINK_DOWN_S) {
            ESP_LOGE(TAG, "sem conexão há muito tempo; reiniciando (saídas nascem fechadas)");
            esp_restart();
        }
    }
}
