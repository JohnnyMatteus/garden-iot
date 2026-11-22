#include "unity.h"
#include "valve_guard.h"

#include <string.h>

void setUp(void) {}
void tearDown(void) {}

static const vg_inputs_t OK = {.reservoir_ok = true, .link_up = true};
static const vg_config_t CFG = {.max_open_s = 1800, .link_loss_close_s = 120, .min_rest_s = 300, .max_cmd_ttl_s = 120};
#define WALL 1763726400LL

static vg_cmd_t open_cmd(const char *id, uint32_t dur, int64_t exp)
{
    vg_cmd_t c;
    memset(&c, 0, sizeof c);
    strcpy(c.id, id);
    c.action = VG_CMD_OPEN;
    c.duration_s = dur;
    c.expires_at = exp;
    return c;
}

static void test_parse_comando_do_contrato(void)
{
    const char *j = "{\"id\": \"01abc\", \"action\": \"open_valve\", \"duration_s\": 60, \"expires_at\": 1763726400}";
    vg_cmd_t c;
    TEST_ASSERT_TRUE(vg_parse_command(j, strlen(j), &c));
    TEST_ASSERT_EQUAL_STRING("01abc", c.id);
    TEST_ASSERT_EQUAL_INT(VG_CMD_OPEN, c.action);
    TEST_ASSERT_EQUAL_UINT32(60, c.duration_s);
    TEST_ASSERT_EQUAL_INT64(1763726400LL, c.expires_at);
}

static void test_parse_recusa_lixo(void)
{
    vg_cmd_t c;
    const char *sem_duracao = "{\"id\":\"a\",\"action\":\"open_valve\",\"expires_at\":5}";
    const char *acao_ruim = "{\"id\":\"a\",\"action\":\"explode\",\"duration_s\":1,\"expires_at\":5}";
    const char *id_ruim = "{\"id\":\"a/b\",\"action\":\"close_valve\"}";
    TEST_ASSERT_FALSE(vg_parse_command(sem_duracao, strlen(sem_duracao), &c));
    TEST_ASSERT_FALSE(vg_parse_command(acao_ruim, strlen(acao_ruim), &c));
    TEST_ASSERT_FALSE(vg_parse_command(id_ruim, strlen(id_ruim), &c));
    TEST_ASSERT_FALSE(vg_parse_command("", 0, &c));
}

static void test_close_sem_duracao_vale(void)
{
    const char *j = "{\"id\":\"c1\",\"action\":\"close_valve\"}";
    vg_cmd_t c;
    TEST_ASSERT_TRUE(vg_parse_command(j, strlen(j), &c));
    TEST_ASSERT_EQUAL_INT(VG_CMD_CLOSE, c.action);
}

static void test_abre_e_fecha_por_tempo(void)
{
    vg_t g;
    vg_init(&g, CFG);
    vg_cmd_t c = open_cmd("a", 60, WALL + 30);
    bool replay;
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &c, OK, 100, WALL, &replay));
    TEST_ASSERT_TRUE(vg_is_open(&g));
    TEST_ASSERT_EQUAL_INT(VG_KEEP, vg_tick(&g, OK, 159));
    TEST_ASSERT_EQUAL_INT(VG_CLOSE_TIMEOUT, vg_tick(&g, OK, 160));
    TEST_ASSERT_FALSE(vg_is_open(&g));
}

static void test_duracao_maior_que_o_teto_e_limitada(void)
{
    vg_t g;
    vg_init(&g, CFG);
    vg_cmd_t c = open_cmd("a", 99999, WALL + 30);
    bool replay;
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &c, OK, 0, WALL, &replay));
    TEST_ASSERT_EQUAL_INT(VG_KEEP, vg_tick(&g, OK, 1799));
    TEST_ASSERT_EQUAL_INT(VG_CLOSE_TIMEOUT, vg_tick(&g, OK, 1800));
}

static void test_novo_pedido_nao_estende_alem_do_teto_desde_a_abertura(void)
{
    vg_t g;
    vg_init(&g, CFG);
    bool replay;
    vg_cmd_t a = open_cmd("a", 1000, WALL + 30);
    vg_cmd_t b = open_cmd("b", 1500, WALL + 30);
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &a, OK, 0, WALL, &replay));
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &b, OK, 900, WALL, &replay));
    TEST_ASSERT_EQUAL_INT(VG_KEEP, vg_tick(&g, OK, 1799));
    TEST_ASSERT_EQUAL_INT(VG_CLOSE_TIMEOUT, vg_tick(&g, OK, 1800));
}

static void test_reservatorio_vazio_recusa_e_fecha(void)
{
    vg_t g;
    vg_init(&g, CFG);
    vg_inputs_t seco = {.reservoir_ok = false, .link_up = true};
    bool replay;
    vg_cmd_t c = open_cmd("a", 60, WALL + 30);
    TEST_ASSERT_EQUAL_INT(VG_REJECT_RESERVOIR_EMPTY, vg_handle(&g, &c, seco, 0, WALL, &replay));
    TEST_ASSERT_FALSE(vg_is_open(&g));

    vg_cmd_t d = open_cmd("d", 60, WALL + 30);
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &d, OK, 10, WALL, &replay));
    TEST_ASSERT_EQUAL_INT(VG_CLOSE_RESERVOIR, vg_tick(&g, seco, 11));
    TEST_ASSERT_FALSE(vg_is_open(&g));
}

static void test_perda_de_conexao_fecha_depois_do_limite(void)
{
    vg_t g;
    vg_init(&g, CFG);
    vg_inputs_t off = {.reservoir_ok = true, .link_up = false};
    bool replay;
    vg_cmd_t c = open_cmd("a", 600, WALL + 30);
    vg_handle(&g, &c, OK, 0, WALL, &replay);
    TEST_ASSERT_EQUAL_INT(VG_KEEP, vg_tick(&g, off, 10));
    TEST_ASSERT_EQUAL_INT(VG_KEEP, vg_tick(&g, off, 129));
    TEST_ASSERT_EQUAL_INT(VG_CLOSE_LINK_LOST, vg_tick(&g, off, 130));
}

static void test_conexao_que_volta_zera_a_contagem(void)
{
    vg_t g;
    vg_init(&g, CFG);
    vg_inputs_t off = {.reservoir_ok = true, .link_up = false};
    bool replay;
    vg_cmd_t c = open_cmd("a", 600, WALL + 30);
    vg_handle(&g, &c, OK, 0, WALL, &replay);
    vg_tick(&g, off, 10);
    vg_tick(&g, OK, 100);
    TEST_ASSERT_EQUAL_INT(VG_KEEP, vg_tick(&g, off, 120));
    TEST_ASSERT_EQUAL_INT(VG_KEEP, vg_tick(&g, off, 239));
    TEST_ASSERT_EQUAL_INT(VG_CLOSE_LINK_LOST, vg_tick(&g, off, 240));
}

static void test_sem_rega_a_perda_de_conexao_nao_faz_nada(void)
{
    vg_t g;
    vg_init(&g, CFG);
    vg_inputs_t off = {.reservoir_ok = true, .link_up = false};
    TEST_ASSERT_EQUAL_INT(VG_KEEP, vg_tick(&g, off, 100000));
}

static void test_comando_expirado_ou_sem_relogio_e_recusado(void)
{
    vg_t g;
    vg_init(&g, CFG);
    bool replay;
    vg_cmd_t velho = open_cmd("a", 60, WALL - 1);
    vg_cmd_t novo = open_cmd("b", 60, WALL + 30);
    TEST_ASSERT_EQUAL_INT(VG_REJECT_EXPIRED, vg_handle(&g, &velho, OK, 0, WALL, &replay));
    TEST_ASSERT_EQUAL_INT(VG_REJECT_STALE_CLOCK, vg_handle(&g, &novo, OK, 0, 0, &replay));
    TEST_ASSERT_FALSE(vg_is_open(&g));
}

static void test_duracao_zero_e_recusada(void)
{
    vg_t g;
    vg_init(&g, CFG);
    bool replay;
    vg_cmd_t c = open_cmd("a", 0, WALL + 30);
    TEST_ASSERT_EQUAL_INT(VG_REJECT_BAD_DURATION, vg_handle(&g, &c, OK, 0, WALL, &replay));
}

static void test_id_repetido_e_reconfirmado_sem_executar_de_novo(void)
{
    vg_t g;
    vg_init(&g, CFG);
    bool replay;
    vg_cmd_t c = open_cmd("a", 60, WALL + 30);
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &c, OK, 0, WALL, &replay));
    TEST_ASSERT_FALSE(replay);
    vg_tick(&g, OK, 60); /* fecha por tempo */
    TEST_ASSERT_FALSE(vg_is_open(&g));
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &c, OK, 70, WALL + 10, &replay));
    TEST_ASSERT_TRUE(replay);
    TEST_ASSERT_FALSE_MESSAGE(vg_is_open(&g), "o reenvio do mesmo id não pode reabrir a válvula");
}

static void test_recusa_repetida_continua_recusada(void)
{
    vg_t g;
    vg_init(&g, CFG);
    vg_inputs_t seco = {.reservoir_ok = false, .link_up = true};
    bool replay;
    vg_cmd_t c = open_cmd("a", 60, WALL + 30);
    TEST_ASSERT_EQUAL_INT(VG_REJECT_RESERVOIR_EMPTY, vg_handle(&g, &c, seco, 0, WALL, &replay));
    TEST_ASSERT_EQUAL_INT(VG_REJECT_RESERVOIR_EMPTY, vg_handle(&g, &c, OK, 5, WALL, &replay));
    TEST_ASSERT_TRUE(replay);
    TEST_ASSERT_FALSE(vg_is_open(&g));
}

static void test_close_sempre_e_aceito_mesmo_sem_relogio_e_reservatorio(void)
{
    vg_t g;
    vg_init(&g, CFG);
    bool replay;
    vg_cmd_t a = open_cmd("a", 60, WALL + 30);
    vg_handle(&g, &a, OK, 0, WALL, &replay);
    vg_cmd_t x;
    memset(&x, 0, sizeof x);
    strcpy(x.id, "x");
    x.action = VG_CMD_CLOSE;
    vg_inputs_t seco = {.reservoir_ok = false, .link_up = false};
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &x, seco, 5, 0, &replay));
    TEST_ASSERT_FALSE(vg_is_open(&g));
}

static void test_parse_estrito_recusa_aninhado_duplicado_e_lixo(void)
{
    vg_cmd_t c;
    const char *aninhado = "{\"id\":\"a\",\"action\":\"close_valve\",\"x\":{\"action\":\"open_valve\"}}";
    const char *duplicado = "{\"id\":\"a\",\"action\":\"close_valve\",\"action\":\"open_valve\"}";
    const char *lixo_depois = "{\"id\":\"a\",\"action\":\"close_valve\"} {}";
    const char *chave_no_valor = "{\"id\":\"a\",\"note\":\"\\\"action\\\":\\\"open_valve\\\"\",\"action\":\"close_valve\"}";
    const char *lista = "{\"id\":\"a\",\"action\":\"close_valve\",\"x\":[1]}";
    TEST_ASSERT_FALSE(vg_parse_command(aninhado, strlen(aninhado), &c));
    TEST_ASSERT_FALSE(vg_parse_command(duplicado, strlen(duplicado), &c));
    TEST_ASSERT_FALSE(vg_parse_command(lixo_depois, strlen(lixo_depois), &c));
    TEST_ASSERT_FALSE(vg_parse_command(chave_no_valor, strlen(chave_no_valor), &c));
    TEST_ASSERT_FALSE(vg_parse_command(lista, strlen(lista), &c));
}

static void test_parse_aceita_campo_desconhecido_escalar(void)
{
    const char *j = " { \"id\" : \"a1\" , \"extra\" : 7 , \"action\" : \"close_valve\" , \"ok\" : true } ";
    vg_cmd_t c;
    TEST_ASSERT_TRUE(vg_parse_command(j, strlen(j), &c));
    TEST_ASSERT_EQUAL_STRING("a1", c.id);
}

static void test_validade_distante_e_recusada(void)
{
    vg_t g;
    vg_init(&g, CFG);
    bool replay;
    vg_cmd_t c = open_cmd("a", 60, WALL + 121);
    TEST_ASSERT_EQUAL_INT(VG_REJECT_TTL_TOO_LONG, vg_handle(&g, &c, OK, 0, WALL, &replay));
    vg_cmd_t gigante = open_cmd("b", 60, 4102444800LL);
    TEST_ASSERT_EQUAL_INT(VG_REJECT_TTL_TOO_LONG, vg_handle(&g, &gigante, OK, 0, WALL, &replay));
    vg_cmd_t ok = open_cmd("c", 60, WALL + 120);
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &ok, OK, 0, WALL, &replay));
}

static void test_descanso_depois_do_timeout_impede_reabrir_na_hora(void)
{
    vg_t g;
    vg_init(&g, CFG);
    bool replay;
    vg_cmd_t a = open_cmd("a", 1800, WALL + 30);
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &a, OK, 0, WALL, &replay));
    TEST_ASSERT_EQUAL_INT(VG_CLOSE_TIMEOUT, vg_tick(&g, OK, 1800));
    vg_cmd_t b = open_cmd("b", 1800, WALL + 1830);
    TEST_ASSERT_EQUAL_INT(VG_REJECT_RESTING, vg_handle(&g, &b, OK, 1801, WALL + 1801 - 30 + 30, &replay));
    TEST_ASSERT_FALSE(vg_is_open(&g));
    vg_cmd_t c = open_cmd("c", 60, WALL + 2160);
    TEST_ASSERT_EQUAL_INT(VG_REJECT_RESTING, vg_handle(&g, &c, OK, 2099, WALL + 2130, &replay));
    vg_cmd_t d = open_cmd("d", 60, WALL + 2250);
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &d, OK, 2100, WALL + 2200, &replay));
}

static void test_fechar_por_reservatorio_nao_gera_descanso(void)
{
    vg_t g;
    vg_init(&g, CFG);
    vg_inputs_t seco = {.reservoir_ok = false, .link_up = true};
    bool replay;
    vg_cmd_t a = open_cmd("a", 600, WALL + 30);
    vg_handle(&g, &a, OK, 0, WALL, &replay);
    TEST_ASSERT_EQUAL_INT(VG_CLOSE_RESERVOIR, vg_tick(&g, seco, 5));
    vg_cmd_t b = open_cmd("b", 60, WALL + 60);
    TEST_ASSERT_EQUAL_INT(VG_ACCEPTED, vg_handle(&g, &b, OK, 6, WALL + 30, &replay));
}

static void test_formatos_de_mensagem(void)
{
    char buf[96];
    int n = vg_format_response(buf, sizeof buf, "abc", true);
    TEST_ASSERT_TRUE(n > 0);
    TEST_ASSERT_EQUAL_STRING("{\"id\":\"abc\",\"accepted\":true}", buf);
    n = vg_format_state(buf, sizeof buf, true, true, 1.5, 1763726400LL);
    TEST_ASSERT_TRUE(n > 0);
    TEST_ASSERT_EQUAL_STRING("{\"valve\":\"open\",\"flow_lpm\":1.50,\"ts\":1763726400}", buf);
    n = vg_format_state(buf, sizeof buf, false, false, 0, 5);
    TEST_ASSERT_EQUAL_STRING("{\"valve\":\"closed\",\"ts\":5}", buf);
    char pequeno[8];
    TEST_ASSERT_EQUAL_INT(-1, vg_format_response(pequeno, sizeof pequeno, "abc", true));
}

static void test_filtro_de_nivel_exige_leituras_seguidas(void)
{
    vg_level_filter_t f;
    vg_level_init(&f, 3);
    TEST_ASSERT_FALSE(vg_level_update(&f, true));
    TEST_ASSERT_FALSE(vg_level_update(&f, true));
    TEST_ASSERT_TRUE(vg_level_update(&f, true));
    TEST_ASSERT_FALSE_MESSAGE(vg_level_update(&f, false), "uma leitura sem água derruba na hora");
    TEST_ASSERT_FALSE(vg_level_update(&f, true));
}

int main(void)
{
    UNITY_BEGIN();
    RUN_TEST(test_parse_comando_do_contrato);
    RUN_TEST(test_parse_recusa_lixo);
    RUN_TEST(test_close_sem_duracao_vale);
    RUN_TEST(test_abre_e_fecha_por_tempo);
    RUN_TEST(test_duracao_maior_que_o_teto_e_limitada);
    RUN_TEST(test_novo_pedido_nao_estende_alem_do_teto_desde_a_abertura);
    RUN_TEST(test_reservatorio_vazio_recusa_e_fecha);
    RUN_TEST(test_perda_de_conexao_fecha_depois_do_limite);
    RUN_TEST(test_conexao_que_volta_zera_a_contagem);
    RUN_TEST(test_sem_rega_a_perda_de_conexao_nao_faz_nada);
    RUN_TEST(test_comando_expirado_ou_sem_relogio_e_recusado);
    RUN_TEST(test_duracao_zero_e_recusada);
    RUN_TEST(test_id_repetido_e_reconfirmado_sem_executar_de_novo);
    RUN_TEST(test_recusa_repetida_continua_recusada);
    RUN_TEST(test_close_sempre_e_aceito_mesmo_sem_relogio_e_reservatorio);
    RUN_TEST(test_parse_estrito_recusa_aninhado_duplicado_e_lixo);
    RUN_TEST(test_parse_aceita_campo_desconhecido_escalar);
    RUN_TEST(test_validade_distante_e_recusada);
    RUN_TEST(test_descanso_depois_do_timeout_impede_reabrir_na_hora);
    RUN_TEST(test_fechar_por_reservatorio_nao_gera_descanso);
    RUN_TEST(test_formatos_de_mensagem);
    RUN_TEST(test_filtro_de_nivel_exige_leituras_seguidas);
    return UNITY_END();
}
