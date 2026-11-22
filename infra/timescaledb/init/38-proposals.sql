-- Propostas de rega do assistente de IA (ADR 0014). O agente só propõe: nada aqui aciona atuador. A rega só nasce
-- quando o dono aprova, e aí passa pela política de segurança da API como qualquer rega manual.
CREATE TABLE garden.irrigation_proposal (
    id               uuid PRIMARY KEY,
    tenant_id        text NOT NULL,
    garden_id        text NOT NULL,
    bed_id           text NOT NULL,
    node_id          text NOT NULL,
    duration_seconds integer NOT NULL CHECK (duration_seconds BETWEEN 1 AND 1800),
    rationale        text NOT NULL,
    sources          jsonb NOT NULL DEFAULT '[]',
    confidence       text NOT NULL CHECK (confidence IN ('high', 'medium', 'low')),
    status           text NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'blocked')),
    violations       jsonb NOT NULL DEFAULT '[]',
    requested_by     text NOT NULL,
    created_at       timestamptz NOT NULL,
    decided_by       text,
    decided_at       timestamptz,
    command_id       uuid,
    FOREIGN KEY (tenant_id, garden_id, bed_id) REFERENCES garden.bed (tenant_id, garden_id, id),
    FOREIGN KEY (tenant_id, garden_id, node_id) REFERENCES garden.node (tenant_id, garden_id, id)
);
CREATE INDEX irrigation_proposal_garden_idx ON garden.irrigation_proposal (tenant_id, garden_id, created_at DESC);

ALTER TABLE garden.irrigation_proposal ENABLE ROW LEVEL SECURITY;
ALTER TABLE garden.irrigation_proposal FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_rw ON garden.irrigation_proposal TO telemetry_tenant
    USING (tenant_id = telemetry.current_tenant()) WITH CHECK (tenant_id = telemetry.current_tenant());
CREATE POLICY ops_read ON garden.irrigation_proposal FOR SELECT TO telemetry_ops USING (true);
CREATE POLICY svc_api_all ON garden.irrigation_proposal TO svc_api_rw USING (true);
GRANT SELECT ON garden.irrigation_proposal TO telemetry_tenant, telemetry_ops, svc_api_rw;
GRANT INSERT ON garden.irrigation_proposal TO telemetry_tenant;
GRANT UPDATE (status, decided_by, decided_at, command_id) ON garden.irrigation_proposal TO telemetry_tenant;
