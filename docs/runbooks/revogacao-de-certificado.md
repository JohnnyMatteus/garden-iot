# Runbook: revogar o certificado de um dispositivo ou serviço

Quando usar: nó perdido, roubado ou comprometido; troca de dono; certificado de serviço vazado. ADR 0009.

Pontos que surpreendem:

- A CRL só vale em **novos** handshakes. Um cliente já conectado continua conectado até a conexão cair: é preciso derrubá-lo.
- Com `auto_rebuild=true` o Vault **não** regenera a CRL ao revogar: sem `pki/crl/rotate` a revogação só vale no rebuild
  periódico (até cerca de 23 h). O `provision.sh --revoke` faz os dois passos; revogar por outro caminho exige girar a CRL à mão.
- O EMQX consulta a CRL a cada `crl_cache.refresh_interval` (1 minuto no ambiente local; defina o de produção). Se a CRL ficar
  indisponível o broker recusa conexões novas (falha fechada): monitore o endereço da CRL.

## Passos

1. **Identifique** o certificado: CN `tenant/horta/no` (ou `svc:<nome>`) e o número de série (`openssl x509 -in nó.pem -noout -serial`,
   ou `vault list pki/certs` e `vault read pki/cert/<serial>` se o arquivo se perdeu).
2. **Revogue e gire a CRL** (local: `infra/vault/provision.sh --revoke <tenant> <horta> <no>`; em produção, no Vault):
   ```bash
   vault write pki/revoke serial_number="<serial no formato aa:bb:...>"
   vault read pki/crl/rotate
   ```
3. **Derrube a conexão atual**, se houver. O client id do nó é o CN (`tenant/horta/no`):
   ```bash
   kubectl -n garden-iot exec emqx-0 -- /opt/emqx/bin/emqx ctl clients kick "<tenant/horta/no>"
   ```
   (local: `docker compose exec emqx /opt/emqx/bin/emqx ctl clients kick ...`). Para um serviço, o client id é o que o serviço
   configura (`bridge`, `svc-api`, `irrigation`).
4. **Espere o refresh da CRL** e confirme que a reconexão é recusada. O teste `TestRevokedCertificateIsRefused`
   (`infra/tests/broker`) faz exatamente isso no ambiente local; em produção, tente conectar com o certificado revogado e espere
   falha no handshake.
5. **Emita o certificado novo**, se o nó continua em uso: `infra/vault/provision.sh <tenant> <horta> <no>` gera a chave no
   provisionamento (o Vault só assina o CSR) e entrega par novo para gravar na partição `devcert` do nó. A chave antiga some com o aparelho
   (ou deve ser apagada dele).
6. **Registre** o incidente: serial, motivo, hora da revogação e hora em que a CRL foi girada.

## Serviço (`svc:*`)

Revogar o certificado de `svc:bridge`, `svc:api` ou `svc:irrigation` derruba o serviço até receber um novo. Emita o novo, atualize
o Secret (`bridge-mtls`, `garden-api-mtls`, `irrigation-mtls`) e reinicie o Deployment. Para a bridge, o client id e a sessão
durável continuam os mesmos, então o que estava enfileirado no EMQX é entregue quando ela voltar (dentro dos 7 dias de retenção).

## Comprometimento da CA

Não coberto: exige uma nova CA, novos certificados de servidor e de todos os dispositivos, e a troca da CA confiada no EMQX e
nos serviços. Não há procedimento testado; é decisão do autor planejar antes de ir a campo.

## Limites

- Janela entre a revogação e a recusa efetiva: `refresh_interval` do EMQX mais o tempo de girar a CRL.
- Um nó fora do ar que ainda guarda o certificado não é detectado até tentar conectar.
