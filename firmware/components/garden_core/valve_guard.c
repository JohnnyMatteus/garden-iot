#include "valve_guard.h"

#include <stdlib.h>
#include <string.h>

static const char *find_value(const char *json, size_t len, const char *key)
{
    char pat[24];
    size_t kl = strlen(key);
    if (kl + 3 > sizeof pat) {
        return NULL;
    }
    pat[0] = '"';
    memcpy(pat + 1, key, kl);
    pat[kl + 1] = '"';
    pat[kl + 2] = '\0';
    for (size_t i = 0; i + kl + 2 <= len; i++) {
        if (memcmp(json + i, pat, kl + 2) != 0) {
            continue;
        }
        const char *p = json + i + kl + 2;
        const char *end = json + len;
        while (p < end && (*p == ' ' || *p == ':')) {
            p++;
        }
        return p < end ? p : NULL;
    }
    return NULL;
}

static bool read_string(const char *json, size_t len, const char *key, char *dst, size_t cap)
{
    const char *p = find_value(json, len, key);
    const char *end = json + len;
    if (p == NULL || *p != '"') {
        return false;
    }
    p++;
    size_t n = 0;
    while (p < end && *p != '"') {
        if (*p == '\\' || n + 1 >= cap) {
            return false; /* escapes e textos longos não fazem parte do contrato */
        }
        dst[n++] = *p++;
    }
    if (p >= end) {
        return false;
    }
    dst[n] = '\0';
    return true;
}

static bool read_int(const char *json, size_t len, const char *key, int64_t *out)
{
    const char *p = find_value(json, len, key);
    if (p == NULL) {
        return false;
    }
    char buf[24];
    size_t n = 0;
    const char *end = json + len;
    while (p < end && n + 1 < sizeof buf && ((*p >= '0' && *p <= '9') || *p == '-')) {
        buf[n++] = *p++;
    }
    if (n == 0) {
        return false;
    }
    buf[n] = '\0';
    *out = strtoll(buf, NULL, 10);
    return true;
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
    char action[16];
    int64_t dur = 0;
    int64_t exp = 0;
    memset(out, 0, sizeof *out);
    if (!read_string(json, len, "id", out->id, sizeof out->id) || !valid_id(out->id) ||
        !read_string(json, len, "action", action, sizeof action)) {
        return false;
    }
    if (strcmp(action, "open_valve") == 0) {
        out->action = VG_CMD_OPEN;
    } else if (strcmp(action, "close_valve") == 0) {
        out->action = VG_CMD_CLOSE;
    } else {
        return false;
    }
    /* close_valve pode vir sem duração e sem validade; open_valve exige as duas. */
    bool has_dur = read_int(json, len, "duration_s", &dur);
    bool has_exp = read_int(json, len, "expires_at", &exp);
    if (out->action == VG_CMD_OPEN && (!has_dur || !has_exp)) {
        return false;
    }
    out->duration_s = (dur < 0 || dur > (int64_t)UINT32_MAX) ? 0 : (uint32_t)dur;
    out->expires_at = exp;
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
        do_close(g);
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
