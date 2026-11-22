#pragma once

/*
 * Intertravamento do nó atuador (ADR 0004). Lógica pura, sem relógio nem GPIO: quem chama passa o tempo e as
 * entradas e executa o que a função decide. Vale mesmo sem nuvem; o pior caso de falha da nuvem é "não rega".
 *
 * Regras:
 *  - tempo máximo de válvula aberta (teto absoluto desde a abertura, qualquer que seja o pedido);
 *  - com reservatório vazio a válvula/bomba não abre, e se esvaziar com a válvula aberta, fecha;
 *  - perdeu a conexão por mais de link_loss_close_s durante uma rega: fecha;
 *  - comando expirado, sem relógio confiável (wall_s == 0), com duração 0 ou com validade distante demais é recusado;
 *    fechar é sempre aceito;
 *  - descanso mínimo depois que a válvula fecha por tempo: um id novo não reabre na hora, então o teto não vira
 *    "1800 s, de novo e de novo";
 *  - idempotência: um id já visto é reconfirmado com o mesmo resultado e não executa de novo. O anel de ids vistos é
 *    finito, mas como a validade do comando é limitada (max_cmd_ttl_s), um id que sai do anel já expirou, salvo se
 *    chegarem mais de VG_SEEN comandos dentro da janela de validade (o descanso limita o estrago nesse caso).
 *
 * Os valores de max_open_s, link_loss_close_s, min_rest_s e max_cmd_ttl_s são propostas para o autor revisar.
 */

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#define VG_ID_MAX 32
#define VG_SEEN 32

typedef enum { VG_CMD_OPEN, VG_CMD_CLOSE } vg_action_t;

typedef struct {
    char id[VG_ID_MAX];
    vg_action_t action;
    uint32_t duration_s;
    int64_t expires_at; /* epoch UTC em segundos */
} vg_cmd_t;

/* Lê o objeto JSON plano do contrato (contracts/mqtt/README.md) com um parser estrito: só objeto de nível único com
 * valores escalares, chave repetida, objeto ou lista aninhados, escape em string e lixo depois do objeto são recusados.
 * false se faltar campo, o id for inválido ou o texto não for exatamente isso. */
bool vg_parse_command(const char *json, size_t len, vg_cmd_t *out);

typedef struct {
    uint32_t max_open_s;
    uint32_t link_loss_close_s;
    uint32_t min_rest_s;    /* descanso depois de um fechamento por tempo */
    uint32_t max_cmd_ttl_s; /* validade máxima aceita: expires_at - agora */
} vg_config_t;

typedef struct {
    bool reservoir_ok;
    bool link_up;
} vg_inputs_t;

typedef enum {
    VG_ACCEPTED = 0,
    VG_REJECT_EXPIRED,
    VG_REJECT_STALE_CLOCK,
    VG_REJECT_BAD_DURATION,
    VG_REJECT_RESERVOIR_EMPTY,
    VG_REJECT_TTL_TOO_LONG,
    VG_REJECT_RESTING,
} vg_verdict_t;

typedef enum {
    VG_KEEP = 0,
    VG_CLOSE_TIMEOUT,
    VG_CLOSE_RESERVOIR,
    VG_CLOSE_LINK_LOST,
} vg_close_reason_t;

typedef struct {
    vg_config_t cfg;
    bool open;
    uint32_t opened_at_s;
    uint32_t deadline_s;
    bool link_lost;
    uint32_t link_lost_since_s;
    bool resting;
    uint32_t rest_until_s;
    char seen_id[VG_SEEN][VG_ID_MAX];
    vg_verdict_t seen_verdict[VG_SEEN];
    uint8_t seen_count;
    uint8_t seen_next;
} vg_t;

void vg_init(vg_t *g, vg_config_t cfg);
bool vg_is_open(const vg_t *g);

/* Aplica um comando. mono_s é um relógio monotônico (uptime); wall_s é o epoch UTC (0 = relógio não confiável).
 * *replayed fica verdadeiro quando o id já tinha sido visto (nada é executado de novo). Depois da chamada, vg_is_open
 * diz se a válvula deve estar aberta. */
vg_verdict_t vg_handle(vg_t *g, const vg_cmd_t *cmd, vg_inputs_t in, uint32_t mono_s, int64_t wall_s, bool *replayed);

/* Chamar periodicamente (1 s). Devolve o motivo quando a válvula tem de fechar agora. */
vg_close_reason_t vg_tick(vg_t *g, vg_inputs_t in, uint32_t mono_s);

/* Formata a resposta do comando e o estado reportado (contrato MQTT). Devolvem o tamanho escrito ou -1 se não coube. */
int vg_format_response(char *buf, size_t cap, const char *id, bool accepted);
int vg_format_state(char *buf, size_t cap, bool open, bool have_flow, double flow_lpm, long long ts);

/* Filtro de nível do reservatório: "há água" só depois de `need` leituras seguidas com água; qualquer leitura sem água
 * zera a contagem na hora. Fio solto, ruído e boia travando intermitente não liberam a bomba. */
typedef struct {
    uint8_t need;
    uint8_t seen;
} vg_level_filter_t;

void vg_level_init(vg_level_filter_t *f, uint8_t need);
bool vg_level_update(vg_level_filter_t *f, bool reading_has_water);
