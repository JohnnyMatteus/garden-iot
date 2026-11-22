# 0004. Intertravamentos de segurança no firmware, independentes da nuvem (G-04)

- **Status:** Proposto
- **Data:** 2026-11-21
- **Id no design doc:** G-04 (seção 13; detalhe na seção 4.2)

## Contexto

Ações físicas (água, bomba) não podem depender da disponibilidade da nuvem ou da rede: uma desconexão durante a rega ou um comando errado pode alagar o canteiro, esvaziar o reservatório ou queimar a bomba.

## Decisão

O nó atuador aplica intertravamentos locais no firmware, que valem mesmo sem nuvem: tempo máximo de válvula aberta; bomba nunca liga com reservatório vazio; fecha tudo se perder conexão por mais de X minutos durante uma rega. Válvulas são normalmente fechadas. O nó valida o intertravamento antes de aceitar um comando e reporta o estado real (aberta/fechada, vazão medida). As regras de segurança da irrigação no domínio (seção 6.4) continuam valendo na nuvem, inclusive para regas manuais.

## Alternativas consideradas

- O design doc não registra alternativas para esta decisão. A preencher pelo autor antes de aceitar.

## Consequências

- O pior caso de falha da nuvem é "não rega", nunca "rega sem parar".
- Regras duplicadas em dois lugares (firmware em C e domínio na nuvem), com testes nos dois (seção 11).
- Os valores (tempo máximo, X minutos) não estão fixados no design doc. O firmware traz uma proposta, configurável em Kconfig, para o autor revisar: 1800 s de teto desde a abertura (casa com o limite da API e o `CHECK` do banco), 120 s sem conexão durante a rega, 300 s de descanso depois de fechar por tempo (para um id novo não renovar o teto) e validade máxima de comando de 120 s (para um id que sai do anel de ids vistos já ter expirado). A lógica está em `firmware/components/garden_core/valve_guard.c`, com testes de host; o app do nó atuador (`firmware/main/actuator_node.c`) não foi compilado nem rodado em placa.
