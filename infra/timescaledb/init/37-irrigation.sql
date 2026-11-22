-- Decisões automáticas de irrigação (uma linha por decisão relevante) e o papel de serviço que as grava.
-- A rega comandada por outro caminho (manual, pela API) continua em garden.command.
CREATE TABLE garden.irrigation_decision (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       text NOT NULL,
    garden_id       text NOT NULL,
    bed_id          text NOT NULL,
    node_id         text NOT NULL,
    decided_at      timestamptz NOT NULL,
    kind            text NOT NULL CHECK (kind IN ('irrigate', 'skip', 'postpone', 'block')),
    reasons         jsonb NOT NULL DEFAULT '[]',
    planned_liters  double precision,
    planned_seconds integer,
    status          text NOT NULL DEFAULT 'decided' CHECK (status IN ('decided', 'completed', 'compensated', 'failed')),
    liters          double precision,
    elapsed_seconds double precision,
    outcome_reason  text,
    finished_at     timestamptz,
    FOREIGN KEY (tenant_id, garden_id, bed_id) REFERENCES garden.bed (tenant_id, garden_id, id)
);
CREATE INDEX irrigation_decision_bed_idx ON garden.irrigation_decision (tenant_id, garden_id, bed_id, decided_at DESC);

ALTER TABLE garden.irrigation_decision ENABLE ROW LEVEL SECURITY;
ALTER TABLE garden.irrigation_decision FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_read ON garden.irrigation_decision FOR SELECT TO telemetry_tenant USING (tenant_id = telemetry.current_tenant());
CREATE POLICY ops_read ON garden.irrigation_decision FOR SELECT TO telemetry_ops USING (true);
CREATE POLICY svc_api_read ON garden.irrigation_decision FOR SELECT TO svc_api_rw USING (true);
GRANT SELECT ON garden.irrigation_decision TO telemetry_tenant, telemetry_ops, svc_api_rw;

-- Papel de serviço da irrigação: lê o catálogo e a telemetria entre tenants, grava decisões e alertas.
CREATE ROLE svc_irrigation_rw NOLOGIN;
GRANT USAGE ON SCHEMA garden, telemetry TO svc_irrigation_rw;
GRANT SELECT ON garden.garden, garden.bed, garden.node, garden.bed_cultivation, garden.alert, garden.node_state,
      garden.irrigation_decision, telemetry.reading TO svc_irrigation_rw;
GRANT INSERT ON garden.alert TO svc_irrigation_rw;
GRANT INSERT, UPDATE ON garden.irrigation_decision TO svc_irrigation_rw;
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['garden.garden', 'garden.bed', 'garden.node', 'garden.bed_cultivation', 'garden.alert',
                             'garden.node_state', 'garden.irrigation_decision', 'telemetry.reading'] LOOP
        EXECUTE format('CREATE POLICY svc_irrigation_all ON %s TO svc_irrigation_rw USING (true) WITH CHECK (true)', t);
    END LOOP;
END $$;
