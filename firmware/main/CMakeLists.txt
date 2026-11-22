# O mesmo componente gera o nó sensor (deep sleep) ou o nó atuador (sempre ligado), escolhido no menuconfig.
if(CONFIG_GARDEN_NODE_ACTUATOR)
    set(node_app "actuator_node.c")
else()
    set(node_app "sensor_node.c" "sensors.c" "node_state.c" "flash_storage.c" "power.c" "mqtt_link.c")
endif()

idf_component_register(
    SRCS ${node_app} "net.c" "cert_store.c"
    INCLUDE_DIRS "."
    REQUIRES garden_core
    PRIV_REQUIRES esp_wifi esp_event esp_netif nvs_flash esp_adc driver mqtt esp_partition
                  esp_timer
)
