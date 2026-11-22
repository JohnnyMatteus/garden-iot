#include "valve_guard.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

/* Parser estrito do objeto plano {"chave": valor, ...}. Valores: string sem escape, inteiro, true, false, null. */
typedef struct {
    const char *p;
    const char *end;
} cur_t;

static void skip_ws(cur_t *c)
{
    while (c->p < c->end && (*c->p == ' ' || *c->p == '\t' || *c->p == '\r' || *c->p == '\n')) {
        c->p++;
    }
}

static bool read_str(cur_t *c, char *dst, size_t cap)
{
    if (c->p >= c->end || *c->p != '"') {
        return false;
    }
    c->p++;
    size_t n = 0;
    while (c->p < c->end && *c->p != '"') {
        if (*c->p == '\\' || (unsigned char)*c->p < 0x20 || n + 1 >= cap) {
            return false; /* escapes, controles e textos longos não fazem parte do contrato */
        }
        dst[n++] = *c->p++;
    }
    if (c->p >= c->end) {
        return false;
    }
    c->p++;
    dst[n] = '\0';
    return true;
}

typedef struct {
    bool has_id, has_action, has_dur, has_exp;
    char id[VG_ID_MAX];
    char action[16];
    int64_t dur, exp;
} fields_t;

static bool read_int_tok(cur_t *c, int64_t *out)
{
    char buf[24];
    size_t n = 0;
    if (c->p < c->end && *c->p == '-') {
        buf[n++] = *c->p++;
    }
    size_t digits = 0;
    while (c->p < c->end && *c->p >= '0' && *c->p <= '9') {
        if (n + 1 >= sizeof buf) {
            return false;
        }
        buf[n++] = *c->p++;
        digits++;
    }
    if (digits == 0) {
        return false;
    }
    buf[n] = '\0';
    *out = strtoll(buf, NULL, 10);
    return true;
}

static bool skip_scalar(cur_t *c)
{
    char tmp[64];
    int64_t v;
    if (c->p < c->end && *c->p == '"') {
        return read_str(c, tmp, sizeof tmp);
    }
    if ((size_t)(c->end - c->p) >= 4 && memcmp(c->p, "true", 4) == 0) {
        c->p += 4;
        return true;
    }
    if ((size_t)(c->end - c->p) >= 5 && memcmp(c->p, "false", 5) == 0) {
        c->p += 5;
        return true;
    }
    if ((size_t)(c->end - c->p) >= 4 && memcmp(c->p, "null", 4) == 0) {
        c->p += 4;
        return true;
    }
    return read_int_tok(c, &v);
}

static bool parse_flat(const char *json, size_t len, fields_t *f)
{
    cur_t c = {json, json + len};
    char key[24];
    memset(f, 0, sizeof *f);
    skip_ws(&c);
    if (c.p >= c.end || *c.p++ != '{') {
        return false;
    }
    skip_ws(&c);
    if (c.p < c.end && *c.p == '}') {
        c.p++;
    } else {
        for (;;) {
            skip_ws(&c);
            if (!read_str(&c, key, sizeof key)) {
                return false;
            }
            skip_ws(&c);
            if (c.p >= c.end || *c.p++ != ':') {
                return false;
            }
            skip_ws(&c);
            if (strcmp(key, "id") == 0) {
                if (f->has_id || !read_str(&c, f->id, sizeof f->id)) {
                    return false;
                }
                f->has_id = true;
            } else if (strcmp(key, "action") == 0) {
                if (f->has_action || !read_str(&c, f->action, sizeof f->action)) {
                    return false;
                }
                f->has_action = true;
            } else if (strcmp(key, "duration_s") == 0) {
                if (f->has_dur || !read_int_tok(&c, &f->dur)) {
                    return false;
                }
                f->has_dur = true;
            } else if (strcmp(key, "expires_at") == 0) {
                if (f->has_exp || !read_int_tok(&c, &f->exp)) {
                    return false;
                }
                f->has_exp = true;
            } else if (!skip_scalar(&c)) { /* campo desconhecido: só escalar (evolução compatível), nunca objeto */
                return false;
            }
            skip_ws(&c);
            if (c.p >= c.end) {
                return false;
            }
            if (*c.p == ',') {
                c.p++;
                continue;
            }
            if (*c.p == '}') {
                c.p++;
                break;
            }
            return false;
        }
    }
    skip_ws(&c);
    return c.p == c.end; /* nada depois do objeto */
}

static bool valid_id(const char *s)
{
    if (*s == '\0') {
        return false;
    }
    for (; *s; s++) {
        bool ok = (*s >= '0' && *s <= '9') || (*s >= 'a' && *s <= 'z') || (*s >= 'A' && *s <= 'Z') || *s == '-' || *s == '_';
        if (!ok) {
            return false;
        }
    }
    return true;
}

bool vg_parse_command(const char *json, size_t len, vg_cmd_t *out)
{
    fields_t f;
    memset(out, 0, sizeof *out);
    if (!parse_flat(json, len, &f) || !f.has_id || !f.has_action || !valid_id(f.id)) {
        return false;
    }
    strcpy(out->id, f.id);
    if (strcmp(f.action, "open_valve") == 0) {
        out->action = VG_CMD_OPEN;
    } else if (strcmp(f.action, "close_valve") == 0) {
        out->action = VG_CMD_CLOSE;
    } else {
        return false;
    }
    /* close_valve pode vir sem duração e sem validade; open_valve exige as duas. */
    if (out->action == VG_CMD_OPEN && (!f.has_dur || !f.has_exp)) {
        return false;
    }
    out->duration_s = (f.dur < 0 || f.dur > (int64_t)UINT32_MAX) ? 0 : (uint32_t)f.dur;
    out->expires_at = f.exp;
    return true;
}

void vg_init(vg_t *g, vg_config_t cfg)
{
    memset(g, 0, sizeof *g);
    g->cfg = cfg;
}

bool vg_is_open(const vg_t *g)
{
    return g->open;
}

static bool seen_lookup(const vg_t *g, const char *id, vg_verdict_t *verdict)
{
    for (uint8_t i = 0; i < g->seen_count; i++) {
        if (strncmp(g->seen_id[i], id, VG_ID_MAX) == 0) {
            *verdict = g->seen_verdict[i];
            return true;
        }
    }
    return false;
}

static void seen_store(vg_t *g, const char *id, vg_verdict_t verdict)
{
    strncpy(g->seen_id[g->seen_next], id, VG_ID_MAX - 1);
    g->seen_id[g->seen_next][VG_ID_MAX - 1] = '\0';
    g->seen_verdict[g->seen_next] = verdict;
    g->seen_next = (uint8_t)((g->seen_next + 1) % VG_SEEN);
    if (g->seen_count < VG_SEEN) {
        g->seen_count++;
    }
}

static void do_close(vg_t *g)
{
    g->open = false;
    g->link_lost = false;
}

static void close_and_rest(vg_t *g, uint32_t mono_s)
{
    do_close(g);
    if (g->cfg.min_rest_s > 0) {
        g->resting = true;
        g->rest_until_s = mono_s + g->cfg.min_rest_s;
    }
}

vg_verdict_t vg_handle(vg_t *g, const vg_cmd_t *cmd, vg_inputs_t in, uint32_t mono_s, int64_t wall_s, bool *replayed)
{
    vg_verdict_t v;
    if (replayed) {
        *replayed = false;
    }
    if (seen_lookup(g, cmd->id, &v)) {
        if (replayed) {
            *replayed = true;
        }
        return v;
    }

    if (cmd->action == VG_CMD_CLOSE) {
        do_close(g);
        seen_store(g, cmd->id, VG_ACCEPTED);
        return VG_ACCEPTED;
    }

    if (wall_s <= 0) {
        v = VG_REJECT_STALE_CLOCK;
    } else if (cmd->expires_at <= wall_s) {
        v = VG_REJECT_EXPIRED;
    } else if (g->cfg.max_cmd_ttl_s > 0 && cmd->expires_at - wall_s > (int64_t)g->cfg.max_cmd_ttl_s) {
        v = VG_REJECT_TTL_TOO_LONG;
    } else if (g->resting && !g->open && (int32_t)(mono_s - g->rest_until_s) < 0) {
        v = VG_REJECT_RESTING;
    } else if (cmd->duration_s == 0) {
        v = VG_REJECT_BAD_DURATION;
    } else if (!in.reservoir_ok) {
        v = VG_REJECT_RESERVOIR_EMPTY;
    } else {
        uint32_t dur = cmd->duration_s;
        if (!g->open) {
            g->opened_at_s = mono_s;
            g->link_lost = false;
        }
        uint32_t cap_end = g->opened_at_s + g->cfg.max_open_s;
        uint32_t want_end = mono_s + (dur > g->cfg.max_open_s ? g->cfg.max_open_s : dur);
        /* o teto conta desde a abertura, então um novo pedido não estende além dele */
        g->deadline_s = (int32_t)(want_end - cap_end) > 0 ? cap_end : want_end;
        g->open = true;
        v = VG_ACCEPTED;
    }
    seen_store(g, cmd->id, v);
    return v;
}

vg_close_reason_t vg_tick(vg_t *g, vg_inputs_t in, uint32_t mono_s)
{
    if (!g->open) {
        return VG_KEEP;
    }
    if (!in.reservoir_ok) {
        do_close(g);
        return VG_CLOSE_RESERVOIR;
    }
    if ((int32_t)(mono_s - g->deadline_s) >= 0 || (int32_t)(mono_s - (g->opened_at_s + g->cfg.max_open_s)) >= 0) {
        close_and_rest(g, mono_s);
        return VG_CLOSE_TIMEOUT;
    }
    if (in.link_up) {
        g->link_lost = false;
    } else {
        if (!g->link_lost) {
            g->link_lost = true;
            g->link_lost_since_s = mono_s;
        }
        if ((int32_t)(mono_s - g->link_lost_since_s) >= (int32_t)g->cfg.link_loss_close_s) {
            do_close(g);
            return VG_CLOSE_LINK_LOST;
        }
    }
    return VG_KEEP;
}

int vg_format_response(char *buf, size_t cap, const char *id, bool accepted)
{
    int n = snprintf(buf, cap, "{\"id\":\"%s\",\"accepted\":%s}", id, accepted ? "true" : "false");
    return (n > 0 && (size_t)n < cap) ? n : -1;
}

int vg_format_state(char *buf, size_t cap, bool open, bool have_flow, double flow_lpm, long long ts)
{
    int n;
    if (have_flow) {
        n = snprintf(buf, cap, "{\"valve\":\"%s\",\"flow_lpm\":%.2f,\"ts\":%lld}", open ? "open" : "closed", flow_lpm, ts);
    } else {
        n = snprintf(buf, cap, "{\"valve\":\"%s\",\"ts\":%lld}", open ? "open" : "closed", ts);
    }
    return (n > 0 && (size_t)n < cap) ? n : -1;
}

void vg_level_init(vg_level_filter_t *f, uint8_t need)
{
    f->need = need;
    f->seen = 0;
}

bool vg_level_update(vg_level_filter_t *f, bool reading_has_water)
{
    if (!reading_has_water) {
        f->seen = 0;
        return false;
    }
    if (f->seen < 255) {
        f->seen++;
    }
    return f->seen >= f->need;
}
