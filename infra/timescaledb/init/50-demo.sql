-- Dados de demonstração (tenant "demo"), só para o ambiente local.
SELECT telemetry.create_tenant_role('demo', 'dev-only-change-me');

INSERT INTO garden.garden (tenant_id, id, name) VALUES ('demo', 'horta-1', 'Horta do quintal');
INSERT INTO garden.bed (tenant_id, garden_id, id, name, crop, irrigation) VALUES
    ('demo', 'horta-1', 'canteiro-1', 'Canteiro de alface', 'alface', 'drip'),
    ('demo', 'horta-1', 'canteiro-2', 'Canteiro de tomate', 'tomate', 'sprinkler');
INSERT INTO garden.node (tenant_id, garden_id, id, kind, bed_id) VALUES
    ('demo', 'horta-1', 'n1', 'sensor', 'canteiro-1'),
    ('demo', 'horta-1', 'n2', 'sensor', 'canteiro-2'),
    ('demo', 'horta-1', 'n3', 'actuator', 'canteiro-1');
INSERT INTO garden.node_state (tenant_id, garden_id, node_id) VALUES ('demo', 'horta-1', 'n3');

-- Usuário de demonstração do front (senha de dev). bcrypt por crypt(): compatível com o verificador da API.
CREATE EXTENSION IF NOT EXISTS pgcrypto;
INSERT INTO garden.app_user (email, tenant_id, role, password_hash)
VALUES ('dono@demo.garden', 'demo', 'owner', crypt('dev-only-change-me', gen_salt('bf', 10)));

INSERT INTO garden.bed_cultivation (tenant_id, garden_id, bed_id, crop, stage, stage_progress, area_m2, flow_lpm, lat, lon, elevation_m, moisture_threshold_pct) VALUES
    ('demo', 'horta-1', 'canteiro-1', 'lettuce', 'mid', 0, 2, 4, -23.55, -46.63, 760, 35),
    ('demo', 'horta-1', 'canteiro-2', 'tomato', 'development', 0.4, 3, 4, -23.55, -46.63, 760, 30);
