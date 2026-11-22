/*
 * Nó atuador (design doc 4.2, ADR 0004): válvula solenoide normalmente fechada e bomba, sempre ligado.
 *
 * A API e a irrigação só enviam comandos; quem decide abrir é este firmware, pelo intertravamento puro
 * de garden_core/valve_guard (testado no host). Ele vale sem nuvem e sem rede: a tarefa de segurança é a única dona
 * do estado do intertravamento e dos relés, e nunca chama o cliente MQTT.
 *
 * Fluxo, sem trava compartilhada com o esp-mqtt (o esp_mqtt_task segura o MQTT_API_LOCK ao despachar eventos e
 * esp_mqtt_client_publish pega o mesmo lock; uma trava nossa na frente dos dois inverteria a ordem e travaria):
 *   handler MQTT  -> só copia o comando para cmd_q (sem lock, sem publish)
 *   tarefa de segurança (1 Hz + comandos) -> vg_handle/vg_tick, relés, e coloca resposta e estado em out_q sem esperar
 *   tarefa de publicação -> tira de out_q e chama esp_mqtt_client_publish; pode bloquear na rede sem afetar a segurança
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
#include "freertos/queue.h"
#include "freertos/task.h"
#include "mqtt_client.h"
#include "net.h"
#include "nvs_flash.h"
#include "sdkconfig.h"
#include "valve_guard.h"

#define TAG "atuador"
#define WIFI_TIMEOUT_MS 20000
#define SNTP_TIMEOUT_MS 10000
#define STATE_PERIOD_S 30
#define CMD_MAX 256
#define OUT_MAX 112
/* Sem conexão por tanto tempo, reinicia o nó (a válvula já foi fechada pelo intertravamento). */
#define RESTART_AFTER_LINK_DOWN_S 600
/* Leituras seguidas com água para o reservatório contar como cheio. */
#define LEVEL_NEED 3

#if CONFIG_GARDEN_WATER_GPIO >= 34 && CONFIG_GARDEN_WATER_GPIO <= 39 && !CONFIG_GARDEN_WATER_EXTERNAL_PULLDOWN
#error "GPIO 34-39 do ESP32 não têm pull-down interno: o sensor de nível precisa de resistor externo para o terra (marque GARDEN_WATER_EXTERNAL_PULLDOWN) ou use outro pino"
#endif

#define RELAY_ON (CONFIG_GARDEN_RELAY_ACTIVE_HIGH ? 1 : 0)
#define RELAY_OFF (CONFIG_GARDEN_RELAY_ACTIVE_HIGH ? 0 : 1)

typedef struct {
    uint16_t len;
    char data[CMD_MAX];
} cmd_msg_t;

typedef enum { OUT_RESPONSE, OUT_STATE } out_kind_t;

typedef struct {
    out_kind_t kind;
    uint16_t len;
    char data[OUT_MAX];
} out_msg_t;

static esp_mqtt_client_handle_t client;
static QueueHandle_t cmd_q;
static QueueHandle_t out_q;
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

    /* Nível: 1 = há água. Pull-down, para fio solto e sensor desconectado lerem 0 (= vazio, bomba bloqueada).
     * GPIO 34-39 não têm pull interno; o #error acima exige o resistor externo. */
    gpio_config_t in = {.pin_bit_mask = 1ULL << CONFIG_GARDEN_WATER_GPIO,
                        .mode = GPIO_MODE_INPUT,
                        .pull_down_en = GPIO_PULLDOWN_ENABLE,
                        .pull_up_en = GPIO_PULLUP_DISABLE};
    ESP_ERROR_CHECK(gpio_config(&in));

    gpio_config_t flow = {.pin_bit_mask = 1ULL << CONFIG_GARDEN_FLOW_GPIO,
                          .mode = GPIO_MODE_INPUT,
                          .pull_up_en = GPIO_PULLUP_ENABLE,
                          .intr_type = GPIO_INTR_POSEDGE};
    ESP_ERROR_CHECK(gpio_config(&flow));
    ESP_ERROR_CHECK(gpio_install_isr_service(0));
    ESP_ERROR_CHECK(gpio_isr_handler_add(CONFIG_GARDEN_FLOW_GPIO, on_flow_pulse, NULL));
}

/* Só a tarefa de segurança chama estas funções: sem espera, sem rede. */
static void post_out(out_kind_t kind, const char *data, int len)
{
    if (len <= 0 || len >= OUT_MAX) {
        return;
    }
    out_msg_t m = {.kind = kind, .len = (uint16_t)len};
    memcpy(m.data, data, (size_t)len);
    if (xQueueSend(out_q, &m, 0) != pdTRUE) {
        ESP_LOGW(TAG, "fila de saída cheia; mensagem descartada");
    }
}

static void post_state(const vg_t *g, bool have_flow, double flow_lpm)
{
    char buf[OUT_MAX];
    int n = vg_format_state(buf, sizeof buf, vg_is_open(g), have_flow, flow_lpm, net_now_utc());
    post_out(OUT_STATE, buf, n);
}

static void handle_command(vg_t *g, vg_level_filter_t *level_view, const cmd_msg_t *m)
{
    vg_cmd_t cmd;
    if (!vg_parse_command(m->data, m->len, &cmd)) {
        ESP_LOGW(TAG, "comando ilegível descartado");
        return;
    }
    /* Para abrir, o reservatório conta como cheio só com leituras seguidas (filtro mantido pelo tick). */
    vg_inputs_t in = {.reservoir_ok = level_view->seen >= level_view->need, .link_up = link_up};
    bool replayed = false;
    vg_verdict_t v = vg_handle(g, &cmd, in, mono_s(), net_now_utc(), &replayed);
    if (!replayed) {
        drive_outputs(vg_is_open(g));
    }
    ESP_LOGI(TAG, "comando %s: veredito %d%s", cmd.id, (int)v, replayed ? " (reenvio, reconfirmado)" : "");
    char buf[OUT_MAX];
    post_out(OUT_RESPONSE, buf, vg_format_response(buf, sizeof buf, cmd.id, v == VG_ACCEPTED));
    post_state(g, false, 0);
}

static void safety_task(void *arg)
{
    (void)arg;
    ESP_ERROR_CHECK(esp_task_wdt_add(NULL)); /* se esta tarefa travar, o watchdog reinicia e as saídas nascem fechadas */
    vg_t guard;
    vg_init(&guard, (vg_config_t){.max_open_s = CONFIG_GARDEN_VALVE_MAX_OPEN_S,
                                  .link_loss_close_s = CONFIG_GARDEN_LINK_LOSS_CLOSE_S,
                                  .min_rest_s = CONFIG_GARDEN_VALVE_REST_S,
                                  .max_cmd_ttl_s = CONFIG_GARDEN_CMD_MAX_TTL_S});
    vg_level_filter_t level;
    vg_level_init(&level, LEVEL_NEED);

    uint32_t last_tick = mono_s();
    uint32_t last_state = 0;
    uint32_t link_down_since = last_tick;
    uint32_t last_pulses = 0;
    for (;;) {
        cmd_msg_t m;
        if (xQueueReceive(cmd_q, &m, pdMS_TO_TICKS(250)) == pdTRUE) {
            handle_command(&guard, &level, &m);
        }
        esp_task_wdt_reset();

        uint32_t now = mono_s();
        if (now - last_tick < 1) {
            continue;
        }
        uint32_t dt = now - last_tick;
        last_tick = now;

        bool has_water = vg_level_update(&level, gpio_get_level(CONFIG_GARDEN_WATER_GPIO) == 1);
        vg_inputs_t in = {.reservoir_ok = has_water, .link_up = link_up};
        vg_close_reason_t why = vg_tick(&guard, in, now);
        if (why != VG_KEEP) {
            drive_outputs(false);
            ESP_LOGW(TAG, "intertravamento fechou a válvula (motivo %d)", (int)why);
        }

        uint32_t pulses = flow_pulses;
        double flow_lpm = ((double)(pulses - last_pulses) / (double)CONFIG_GARDEN_FLOW_PULSES_PER_LITER) * 60.0 / (double)dt;
        last_pulses = pulses;
        if (why != VG_KEEP || now - last_state >= STATE_PERIOD_S) {
            post_state(&guard, true, flow_lpm);
            last_state = now;
        }

        if (link_up) {
            link_down_since = now;
        } else if (now - link_down_since > RESTART_AFTER_LINK_DOWN_S) {
            ESP_LOGE(TAG, "sem conexão há muito tempo; reiniciando (saídas nascem fechadas)");
            esp_restart();
        }
    }
}

static void publisher_task(void *arg)
{
    (void)arg;
    for (;;) {
        out_msg_t m;
        if (xQueueReceive(out_q, &m, portMAX_DELAY) != pdTRUE || client == NULL) {
            continue;
        }
        if (m.kind == OUT_RESPONSE) {
            esp_mqtt_client_publish(client, TOPIC_CMD_RESPONSE, m.data, m.len, 1, 0);
        } else {
            esp_mqtt_client_publish(client, TOPIC_STATE, m.data, m.len, 1, 1);
        }
    }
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
        /* Só copia: este handler roda com o MQTT_API_LOCK na mão. Comando fragmentado ou grande é descartado. */
        if (ev->current_data_offset == 0 && ev->data_len == ev->total_data_len && ev->data_len > 0 && ev->data_len <= CMD_MAX) {
            cmd_msg_t m = {.len = (uint16_t)ev->data_len};
            memcpy(m.data, ev->data, (size_t)ev->data_len);
            if (xQueueSend(cmd_q, &m, 0) != pdTRUE) {
                ESP_LOGW(TAG, "fila de comandos cheia; comando descartado");
            }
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

void app_main(void)
{
    /* Primeiro as saídas e a tarefa de segurança, antes de qualquer rede: o nó nunca liga com a válvula aberta. */
    init_gpio();
    cmd_q = xQueueCreate(4, sizeof(cmd_msg_t));
    out_q = xQueueCreate(8, sizeof(out_msg_t));
    configASSERT(cmd_q != NULL && out_q != NULL);

    esp_err_t err = nvs_flash_init();
    if (err == ESP_ERR_NVS_NO_FREE_PAGES || err == ESP_ERR_NVS_NEW_VERSION_FOUND) {
        ESP_ERROR_CHECK(nvs_flash_erase());
        err = nvs_flash_init();
    }
    ESP_ERROR_CHECK(err);

    const esp_task_wdt_config_t wdt = {.timeout_ms = CONFIG_GARDEN_WDT_TIMEOUT_S * 1000, .idle_core_mask = 0, .trigger_panic = true};
    ESP_ERROR_CHECK(esp_task_wdt_init(&wdt));
    BaseType_t ok = xTaskCreate(safety_task, "seguranca", 4096, NULL, configMAX_PRIORITIES - 2, NULL);
    configASSERT(ok == pdPASS);
    ok = xTaskCreate(publisher_task, "publica", 4096, NULL, 4, NULL);
    configASSERT(ok == pdPASS);

    if (net_connect(WIFI_TIMEOUT_MS)) {
        net_sync_time(SNTP_TIMEOUT_MS);
    }
    if (!start_mqtt()) {
        ESP_LOGE(TAG, "MQTT não iniciou; o nó segue com a válvula fechada e reinicia pela falta de conexão");
    }
}
