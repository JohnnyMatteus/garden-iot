# 0013. Confirmação de entrega da telemetria e reinício do broker

- **Status:** Aceito em 2026-11-22: parte A implementada; parte B pela opção 1 (sessão durável, nó único), ainda não exercitada no CI
- **Data:** 2026-11-22

## Contexto

O teste `TestBrokerRestartLosesNothing` reinicia o EMQX no meio da simulação e perdeu 90 de 1800 leituras (15 lotes), com o banco em 1710. Dois mecanismos de perda, confirmados em fonte (quanto cada um pesou naquele run não foi medido):

- **A. PUBACK 0x10.** O EMQX responde ao publicador com reason code `0x10` (No matching subscribers) quando o roteamento não encontra nenhum assinante. Em `emqx_channel.erl` (v5.8.6): `puback_reason_code(PacketId, Msg, [] = PubRes)` devolve `?RC_NO_MATCHING_SUBSCRIBERS` e `?RC_NO_MATCHING_SUBSCRIBERS` é `16#10` (https://raw.githubusercontent.com/emqx/emqx/v5.8.6/apps/emqx/src/emqx_channel.erl, https://raw.githubusercontent.com/emqx/emqx/v5.8.6/apps/emqx/include/emqx_mqtt.hrl). O EMQX 5.8 guarda sessões e assinaturas na memória do nó; depois do reinício, os publicadores reconectam antes de a bridge assinar de novo (no CI, a assinatura voltou 6 s depois da queda). O paho.golang v0.23.0 só trata `ReasonCode >= 0x80` como erro (`publishQoS12`, https://raw.githubusercontent.com/eclipse-paho/paho.golang/v0.23.0/paho/client.go), e o simulador descartava a resposta: o lote era dado como entregue e perdido.
- **B. Estado em memória do broker.** O PUBACK do EMQX confirma o roteamento, não a leitura pela bridge. A mensagem aceita fica na fila ou nas inflight da sessão, em memória, e some se o nó reiniciar antes de a bridge confirmá-la. A documentação do EMQX descreve sessões regulares como "state is lost when the EMQX node restarts" (https://docs.emqx.com/en/emqx/latest/durability/durability_introduction.html). Sessões duráveis existem na 5.8.6 open source em nó único: `emqx_durable_storage` é app comum às duas edições e o backend `emqx_ds_builtin_local` entra no perfil CE (`apps/emqx_ds_backends`). A doc da 5.8 abre dizendo que o recurso é Enterprise, mas mais adiante descreve que "in the open-source edition, session data is only stored on the current node" e é restaurado quando o nó volta (https://github.com/emqx/emqx-docs/blob/release-5.8/en_US/guides/durability/durability_introduction.md). O que é só Enterprise é a réplica (`emqx_ds_builtin_raft`) e a assinatura compartilhada durável (`emqx_ds_shared_sub`, BSL), que a doc da 5.8 ainda dá como não suportada. A bridge usa `$share/bridge/...`, então ligar sessões duráveis sem mudar a assinatura não a protege.

No firmware, o `esp-mqtt` do ESP-IDF v5.4.1 (submódulo no commit `cac1552e62b0474c162547b7cce345d7cd1aecfe`) só escreve o reason code do PUBACK no log (`esp_mqtt5_parse_puback`, `ESP_LOGI`) e não o expõe em `MQTT_EVENT_PUBLISHED` (https://raw.githubusercontent.com/espressif/esp-mqtt/cac1552e62b0474c162547b7cce345d7cd1aecfe/mqtt5_client.c). A versão atual do esp-mqtt expõe `event->reason_code` (https://raw.githubusercontent.com/espressif/esp-mqtt/master/mqtt5_client.c); não verifiquei em qual versão do ESP-IDF isso chega.

## Decisão

**Parte A (implementada).** O publicador só considera entregue uma publicação de telemetria quando o PUBACK confirma roteamento: `tools/fleet-sim/internal/publisher` passa a tratar `0x10` em `/telemetria` como falha (`ErrNoMatchingSubscribers`), e a repetição existente (`fleet.publish`, janela `-retry`) reenvia até a bridge reassinar. Só a telemetria exige assinante: estado e LWT podem não ter nenhum.

A premissa é a ACL: só `svc:bridge` pode assinar `horta/+/+/+/telemetria` (`infra/emqx/acl.conf`; `svc:api` e `svc:irrigation` assinam apenas `estado` e `cmd/resposta`; dispositivos assinam só o próprio `cmd`). Por isso `0x10` equivale a "nenhuma réplica da bridge assinada". Se outro assinante passar a casar esse tópico (um painel, por exemplo), `0x10` deixa de proteger e esta decisão precisa ser revista. Os publicadores `api` e `irrigation` (comandos) têm outra semântica: `0x10` ali significa nó sem assinatura de `cmd`, tratada pelo gêmeo digital (ADR 0003), e não foi alterada.

**Parte B (opção 1 aceita pelo autor em 2026-11-22): sessão durável do EMQX 5.8.6 open source, nó único, bridge único com client id fixo e assinatura sem `$share`.**

Alternativas não adotadas: confirmação fim a fim pela aplicação (ack da bridge ao nó, com mudança de firmware e de ACL), EMQX Enterprise (réplica e assinatura compartilhada durável, com troca de licença) e aceitar a janela. A opção 2 fica como evolução.

Feito no repositório:

- `infra/emqx/emqx.conf`: `durable_sessions.enable = true`, `durable_sessions.message_retention_period = "7d"`, `durable_storage.messages.backend = builtin_local`, `n_shards = 2`. Nome do nó (`emqx@127.0.0.1`) e `data_dir` já eram fixos e o volume `emqx-data` guarda o estado; o comentário no arquivo explica por que não mudar.
- `infra/emqx/acl.conf`: a bridge assina `horta/+/+/+/telemetria` sem `$share`. A linha `$share/bridge/...` foi removida por redundante: `emqx_channel` (`do_check_sub_authzs2`, v5.8.6) autoriza só o filtro real de uma assinatura compartilhada, então a ACL **não** consegue impedir uma segunda bridge em `$share`. O que impede é o client id fixo (a conexão nova derruba a antiga).
- Bridge (`services/bridge`): assinatura simples; `BRIDGE_MQTT_SHARE_GROUP` removido; `BRIDGE_MQTT_SESSION_EXPIRY` passa a 168h (igual à retenção). A bridge que recebe DISCONNECT 0x8E (sessão assumida) encerra com `ErrSessionTakenOver` em vez de reconectar, para duas bridges não se derrubarem em laço.
- Testes: `TestBrokerRestartLosesNothing` mantido como estava; novos `TestBrokerRestartWithBridgeStoppedLosesNothing` (bridge parada durante o reinício; exige que parte das leituras ainda esteja só no broker antes de religá-la), `TestSecondBridgeSameClientIDLosesNothing`, `TestSecondBridgeOtherClientIDDoesNotDuplicateRows` e `TestOnlyBridgeSubscribesToTelemetry` (ACL). O `TestMain` do pacote para a bridge do compose durante a execução (senão ela entregaria as mensagens e nenhum teste provaria a sessão do próprio teste) e a religa no fim.

O que o fonte da v5.8.6 confirma (arquivos em `emqx/emqx@v5.8.6`):

- Chaves: `emqx_schema.erl` (`durable_sessions`: `enable` padrão `false`, `message_retention_period` padrão `1d`, `session_gc_interval` padrão `10m`, `heartbeat_interval` padrão `5s`) e `emqx_ds_schema.erl` (`durable_storage.messages`: no perfil CE o único backend é `builtin_local`, padrão; `n_shards` padrão 16; `data_dir` opcional, padrão `emqx:data_dir()`; `local_write_buffer.flush_interval` oculto, padrão 100 ms, e `max_items` padrão 1000).
- Backend: `emqx_ds_backends/rebar.config.script` inclui só `emqx_ds_builtin_local` no perfil CE (o `builtin_raft` é do EE); o README do backend diz que ele não serve a cluster. É RocksDB local em `data_dir`.
- Sessão: usa o armazenamento durável quando o Session Expiry do CONNECT é maior que 0 (`emqx_session:choose_impl_candidates`); o expiry de um cliente MQTT 5 vem do próprio CONNECT (`emqx_channel:expiry_interval`), e `mqtt.session_expiry_interval` (2h) só vale para MQTT 3. O estado das sessões fica em tabelas `rocksdb_copies` e a tabela de rotas das assinaturas duráveis em `disc_copies` (mria).
- **O que é persistido antes do PUBACK: só o enfileiramento.** `emqx_broker:do_publish` chama `emqx_persistent_message:persist/1`, que só grava se há rota durável para o tópico (`has_any_route`) e o faz com `emqx_ds:store_batch(..., #{sync => false})`; em `emqx_ds_buffer` isso é um `gen_server:cast` que devolve `ok` na hora, e `ok` vira `[persisted]` e PUBACK 0x00. A escrita em si acontece depois: o buffer descarrega a cada 100 ms ou com 1000 itens e faz `rocksdb:write_batch` com WAL ligado (`disable_wal = false`). Não encontrei `sync`/fsync explícito no código do EMQX; que o WAL não é sincronizado a cada escrita é inferência do padrão do RocksDB, não verificada.
- Expiração e retenção: a documentação do EMQX descreve `message_retention_period` como o tempo em que o broker guarda mensagens enviadas a sessões duráveis, e diz que as mensagens somem quando a sessão expira. Com o Session Expiry de 168h da bridge e retenção de 7d, uma bridge fora do ar por mais de 7 dias perde o que estava enfileirado.

Efeito sobre o PUBACK 0x10: enquanto a sessão da bridge existir, a rota durável existe, então o broker devolve 0x00 mesmo com a bridge desconectada ou depois de um reinício. O 0x10 passa a ocorrer só antes da primeira assinatura ou depois de a sessão expirar, e o tratamento da parte A continua valendo.

## Garantia e limite reais

- **Garantido pelo código e pelos testes unitários:** o simulador não dá por entregue telemetria que o broker descartou por falta de assinante; a bridge e o persist são at-least-once com idempotência no banco (ADR 0011); uma segunda bridge com o mesmo client id faz a primeira encerrar (teste com broker em memória).
- **Esperado pela opção 1, ainda não exercitado:** os testes de integração acima só rodam no CI (`e2e`). Até o primeiro verde deles, o reinício do broker com a bridge parada ou ligada deve ser tratado como hipótese.
- **Limites que a opção 1 não remove:**
  - **Um nó, um disco.** `builtin_local` não replica. Perder o volume `emqx-data` (ou trocar o nome do nó) perde a sessão e tudo que estava enfileirado nela. Backup do volume, ver runbooks.
  - **Janela de escrita.** O PUBACK sai antes de a mensagem estar no RocksDB. Numa parada abrupta do processo (kill -9, falha do host, queda de energia) podem se perder as mensagens ainda no buffer (até 100 ms ou 1000 itens) e, se o WAL não for sincronizado, as que só estavam no cache do sistema operacional. O `terminate` do buffer faz flush, então o desligamento limpo deveria cobrir; não verifiquei que o `docker restart` chega a ele sem SIGKILL (`stop_grace_period: 30s` no compose).
  - **Uma bridge ativa.** Escalar a bridge exige particionar os filtros por client id, não réplicas no mesmo grupo. Segunda bridge com outro client id recebe cópia de tudo (duplicadas descartadas pelo banco, ADR 0011), sem perda.
  - **Prazo de ausência da bridge:** 7 dias (retenção e Session Expiry).
  - **Firmware (corrigido em parte, ver a seção seguinte).** O esp-mqtt fixado não expõe o reason code do PUBACK. A sessão durável **não** cobre o aparelho sozinha: sem enxergar o 0x10, o nó apaga o lote do buffer offline quando o PUBACK de uma publicação original vem com 0x10 (sessão da bridge ainda inexistente ou expirada). O que a opção 1 cobre é o reinício do broker, com a sessão e a rota durável intactas.
- **Quando passar para a opção 2** (ack fim a fim pela aplicação): bridge com réplicas, ou broker que precise sobreviver à perda do disco.

## Retransmissão com DUP no firmware

Cadeia lida no fonte (esp-mqtt `cac1552e`, `mqtt_client.c`): `mqtt_resend_queued` reenvia com DUP todo QoS 1 em estado TRANSMITTED, por dois caminhos: a cada `message_retransmit_timeout` (padrão 1 s, `MQTT_DEFAULT_RETRANSMIT_TIMEOUT_MS`) e depois de uma reconexão automática (o item continua no outbox). Antes só os itens ainda não transmitidos saem sem DUP. O firmware anterior aceitava qualquer `MQTT_EVENT_PUBLISHED`.

No EMQX v5.8.6, `emqx_persistent_message:needs_persistence/1` devolve `not get_flag(dup, Msg)`, e uma mensagem não persistida cujo tópico só tem rota durável termina em PUBACK 0x10. Mas o caminho normal de publicação limpa o flag antes disso: `emqx_channel` chama `emqx_broker:publish(Msg)` (sem `bypass_hook`), que em `eval_hook_and_publish` executa `run_fold('message.publish', [], emqx_message:clean_dup(Msg))` e só então `do_publish` e `persist_publish`. Por esse caminho, DUP=1 **é** persistido e roteado. O `needs_persistence` só barra DUP em mensagens que entram por `bypass_hook`, o que o canal MQTT não faz. Portanto a perda por DUP aventada na revisão não se confirma no fonte; ela só valeria se esse `clean_dup` não estivesse no caminho, o que o teste `TestDupPublishWithBridgeStoppedIsStillDelivered` verifica no broker real (bridge parada, PUBLISH cru com DUP=1 e packet id novo: espera PUBACK 0x00 e entrega quando a bridge volta). Esse teste só roda no CI.

Mesmo assim o firmware deixou de depender disso, porque retransmitir com DUP também gera duplicata e esconde falha:

- `firmware/components/garden_core/include/mqtt_policy.h`: `message_retransmit_timeout` = 3 × o tempo que o nó espera o PUBACK (30 s contra 10 s) e `disable_auto_reconnect = true`. As opções `.session.message_retransmit_timeout` e `.network.disable_auto_reconnect` existem em `esp_mqtt_client_config_t` (`include/mqtt_client.h` do commit fixado). Com reconexão desligada, o estado WAIT_RECONNECT só sai por `esp_mqtt_client_reconnect`, que o firmware não chama, então o item TRANSMITTED não é reenviado por esse caminho; o outbox é apagado quando o cliente para (`outbox_delete_all_items` no fim da tarefa).
- `mqtt_link.c` falha a publicação assim que chega `MQTT_EVENT_DISCONNECTED` e o lote continua na fila em flash; o próximo ciclo o publica como publicação nova (at-least-once, deduplicado por sequência).
- Teste de host `firmware/test/host/test_mqtt_policy.c` fixa a relação (retransmissão > espera do PUBACK, sem reconexão). Ele confere a configuração, não o comportamento do esp-mqtt, e não pude rodar o CMake aqui; compilei e executei a mesma verificação com `cc`. O build do firmware e o comportamento no aparelho continuam sem exercício.
- Preço: uma queda do Wi-Fi ou do broker no meio do ciclo não é mais retomada dentro dele; o lote espera o próximo ciclo.

O que sobra sem o reason code: PUBACK 0x10 de publicação original (sessão da bridge inexistente ou expirada, ou bridge nunca conectada) ainda apaga o lote; a janela de escrita descrita acima; e qualquer outra causa de 0x10. Resolver isso de vez exige ESP-IDF cujo esp-mqtt exponha `reason_code` ou o ack fim a fim (opção 2).

Publicadores Go: o simulador usa `CleanStartOnInitialConnection: true` e não pede Session Expiry, então não retoma sessão e republica sem DUP (`fleet.publish`); o autopaho só marca `Duplicate` ao retomar sessão existente (`paho/session/state/state.go`, laço de reenvio), o que a API e a irrigação não fazem mais depois da mudança abaixo.

## Escopo da sessão durável e substituição da bridge

- `durable_sessions.enable` é global, mas só vale para sessões com Session Expiry > 0 (`emqx_session:choose_impl_candidates`: com expiry 0 a sessão é `emqx_session_mem`). Nós ESP32 (esp-mqtt sem Session Expiry) e o simulador já eram expiry 0; a API e a irrigação tinham 3600 e passaram a 0, de modo que só a bridge é durável. Retained, assinaturas e comando com Correlation Data e Response Topic seguem pelo caminho normal; `TestNonDurableClientsKeepRetainedAndRequestResponse` (`infra/tests/broker`) confere isso no broker real. Custo: sem fila de mensagens enquanto a API ou a irrigação estão fora do ar, o que o gêmeo digital já trata por expiração.
- Substituição: a bridge que recebe DISCONNECT 0x8E sai com código 0 e o compose a reinicia só em falha (`restart: on-failure`), então a derrotada não volta para derrubar a outra. Em Kubernetes, `replicas: 1` com `strategy: Recreate`, para não haver duas bridges (Deployment reinicia o container mesmo com código 0, então a garantia ali vem da estratégia, não do código de saída).
- Harness: o `TestMain` do pacote de integração falha se não conseguir parar a bridge do compose ou confirmar que parou, e a ausência de PKI falha no CI (`CI` definido) em vez de pular.

## Consequências

- O comportamento do simulador é testado por `routing_test.go` apenas na lógica de decisão; o reinício do EMQX só o CI exercita.
- Se `TestBrokerRestartLosesNothing` ou o caso com a bridge parada apontarem perda no CI, a causa a investigar é a janela de escrita acima, não timeout nem espera no teste.
- Um EMQX que não leia o `emqx.conf` novo falha ao subir; o CI `e2e` é o primeiro lugar em que isso aparece.
