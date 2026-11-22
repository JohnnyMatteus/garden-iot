-- Usuários do front-end. Não há RLS: o login acontece antes de o tenant ser conhecido, então só o papel
-- de serviço da API (svc_api_rw) lê a tabela; os papéis tenant_<id> e telemetry_ops não têm acesso.
-- password_hash é bcrypt ($2a$/$2b$), gerado fora do banco (cmd/useradd) ou por crypt() no seed de dev.
CREATE TABLE garden.app_user (
    email         text PRIMARY KEY CHECK (email = lower(email) AND email ~ '^[^@\s]+@[^@\s]+$'),
    tenant_id     text NOT NULL CHECK (tenant_id ~ '^[a-z0-9-]{1,32}$'),
    role          text NOT NULL CHECK (role IN ('owner', 'operator', 'viewer')),
    password_hash text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);
REVOKE ALL ON garden.app_user FROM PUBLIC;
GRANT SELECT ON garden.app_user TO svc_api_rw;
