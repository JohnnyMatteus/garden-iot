-- Contexto Cultivo: o que está plantado em cada canteiro e os parâmetros que o planejador de irrigação usa.
-- A irrigação lê este cadastro do banco (antes vinha de um JSON); a API o edita em nome do dono da horta.
CREATE TABLE garden.bed_cultivation (
    tenant_id              text NOT NULL,
    garden_id              text NOT NULL,
    bed_id                 text NOT NULL,
    crop                   text NOT NULL CHECK (crop IN ('tomato', 'lettuce', 'carrot', 'pepper')),
    stage                  text NOT NULL CHECK (stage IN ('initial', 'development', 'mid', 'late')),
    stage_progress         double precision NOT NULL DEFAULT 0 CHECK (stage_progress BETWEEN 0 AND 1),
    planted_on             date,
    area_m2                double precision NOT NULL CHECK (area_m2 > 0),
    flow_lpm               double precision NOT NULL CHECK (flow_lpm > 0),
    lat                    double precision NOT NULL CHECK (lat BETWEEN -90 AND 90),
    lon                    double precision NOT NULL CHECK (lon BETWEEN -180 AND 180),
    elevation_m            double precision NOT NULL DEFAULT 0,
    moisture_threshold_pct double precision NOT NULL CHECK (moisture_threshold_pct BETWEEN 0 AND 100),
    updated_at             timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, garden_id, bed_id),
    FOREIGN KEY (tenant_id, garden_id, bed_id) REFERENCES garden.bed (tenant_id, garden_id, id)
);

ALTER TABLE garden.bed_cultivation ENABLE ROW LEVEL SECURITY;
ALTER TABLE garden.bed_cultivation FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_rw ON garden.bed_cultivation TO telemetry_tenant
    USING (tenant_id = telemetry.current_tenant()) WITH CHECK (tenant_id = telemetry.current_tenant());
CREATE POLICY ops_read ON garden.bed_cultivation FOR SELECT TO telemetry_ops USING (true);
CREATE POLICY svc_api_all ON garden.bed_cultivation TO svc_api_rw USING (true);
GRANT SELECT ON garden.bed_cultivation TO telemetry_tenant, telemetry_ops, svc_api_rw;
GRANT INSERT, UPDATE ON garden.bed_cultivation TO telemetry_tenant;
