# 0015. Assistente de IA que só propõe: porta do provedor, validação e aprovação do dono

- **Status:** Proposto
- **Data:** 2026-11-22
- **Id no design doc:** seção 8 e ADR 0006 (G-06)

## Contexto

O ADR 0006 decide que o agente nunca aciona atuador e que `propose_irrigation_change` gera uma proposta com aprovação do
dono. O design doc cita LangGraph e ferramentas MCP; o backend do projeto é Go.

## Decisão

- **Porta `Advisor`** (`services/api/application`): recebe um `AdvisorInput` montado pela API (umidade, temperatura, faixa da
  cultura, válvula, alertas e decisões recentes do canteiro) e devolve um `Advice` estruturado. O assistente não recebe
  ferramentas nem credenciais de escrita; ler o contexto é trabalho da API.
- **Adaptador** `infrastructure/advisor/claude`, com o SDK oficial da Anthropic em Go, modelo padrão `claude-opus-5-5`
  (`API_ADVISOR_MODEL`). Sem `ANTHROPIC_API_KEY` o assistente fica desligado e `POST .../proposals` responde 503: nada é
  simulado. **Não foi exercitado contra o serviço real**; o teste usa um servidor local que imita `/v1/messages`.
  Textos de usuário (nome do canteiro, alertas) viajam como dado na mensagem do usuário, nunca no prompt de sistema; resposta
  fora do formato recebe uma segunda tentativa e depois vira erro; `stop_reason: refusal` vira indisponível. Fallback de
  recusa do lado do servidor não foi ligado (não verifiquei os campos no SDK).
- **Validação determinística** antes de qualquer uso (`domain.Advice.Validate`): duração dentro do teto da política,
  justificativa não vazia, confiança válida. Filtro de conteúdo (`MentionsChemicals`) barra produto químico e dosagem
  (design doc, não-objetivos): a proposta nasce `blocked`. A pré-checagem usa as mesmas regras de segurança da rega manual.
- **Proposta** (`garden.irrigation_proposal`): `pending`, `approved`, `rejected` ou `blocked`. Vale por 30 minutos.
- **Aprovação**: só o `owner` (`POST .../proposals/{id}/approve`). A proposta é reservada de forma atômica (duas aprovações
  não geram dois comandos) e a rega nasce por `RequestIrrigation`, com a política reavaliada nas condições do momento; se ela
  recusar, a proposta volta a `pending`. Quem pede a proposta é `owner` ou `operator`; `viewer` não.
- A sugestão baixa confiança é devolvida como tal (`confidence: low`) para a tela mostrar como incerta.

## O que não foi feito

- Tela no front para pedir, ver e aprovar propostas.
- LangGraph, MCP, visão (foto da folha) e RAG com fonte citada, nem os evals de recusa química do design doc. Quem hoje barra
  o químico é o filtro de palavras, que é conservador e incompleto; o eval cobriria o que ele não pega.
- Fallback de recusa do servidor da Anthropic.

## Alternativas consideradas

- Agente com ferramentas (tool use) que consulta os dados sozinho: mais flexível, mas amplia a superfície de injeção de
  prompt; aqui a API entrega o contexto e valida a saída.
- Deixar o assistente chamar `RequestIrrigation`: viola o ADR 0006.

## Consequências

- Nenhuma rega sai do modelo sem regra determinística e sem o dono.
- Custo e latência de uma chamada de LLM por pedido (limite de 45 s); a falha do provedor não afeta a rega.
