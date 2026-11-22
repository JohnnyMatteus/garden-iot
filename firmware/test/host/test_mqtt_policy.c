#include "mqtt_policy.h"
#include "unity.h"

void setUp(void) {}
void tearDown(void) {}

static void test_cliente_nao_retransmite_durante_a_espera_do_puback(void)
{
    TEST_ASSERT_FALSE(mqtt_policy_may_retransmit_while_waiting());
    TEST_ASSERT_GREATER_THAN(GARDEN_MQTT_ACK_TIMEOUT_MS, GARDEN_MQTT_RETRANSMIT_TIMEOUT_MS);
}

static void test_sem_reconexao_automatica_dentro_do_ciclo(void)
{
    TEST_ASSERT_TRUE(GARDEN_MQTT_DISABLE_AUTO_RECONNECT);
}

int main(void)
{
    UNITY_BEGIN();
    RUN_TEST(test_cliente_nao_retransmite_durante_a_espera_do_puback);
    RUN_TEST(test_sem_reconexao_automatica_dentro_do_ciclo);
    return UNITY_END();
}
