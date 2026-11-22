package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/JohnnyMatteus/garden-iot/services/api/domain"
)

func collect[T any](rows pgx.Rows, scan func(pgx.Rows) (T, error)) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (d *DB) ListGardens(ctx context.Context, tenant string) (out []domain.Garden, err error) {
	err = d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		rows, qerr := tx.Query(ctx, `SELECT id, name, created_at FROM garden.garden ORDER BY id`)
		if qerr != nil {
			return qerr
		}
		out, qerr = collect(rows, func(r pgx.Rows) (g domain.Garden, e error) {
			e = r.Scan(&g.ID, &g.Name, &g.CreatedAt)
			return
		})
		return qerr
	})
	return out, mapErr(err)
}

func (d *DB) GetGarden(ctx context.Context, tenant, id string) (g domain.Garden, err error) {
	err = d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, name, created_at FROM garden.garden WHERE id = $1`, id).Scan(&g.ID, &g.Name, &g.CreatedAt)
	})
	return g, mapErr(err)
}

func (d *DB) CreateGarden(ctx context.Context, tenant string, g domain.Garden) (out domain.Garden, err error) {
	err = d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO garden.garden (tenant_id, id, name) VALUES ($1, $2, $3)
			RETURNING id, name, created_at`, tenant, g.ID, g.Name).Scan(&out.ID, &out.Name, &out.CreatedAt)
	})
	return out, mapErr(err)
}

func (d *DB) ListBeds(ctx context.Context, tenant, gardenID string) (out []domain.Bed, err error) {
	err = d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		rows, qerr := tx.Query(ctx, `SELECT id, garden_id, name, crop, irrigation FROM garden.bed WHERE garden_id = $1 ORDER BY id`, gardenID)
		if qerr != nil {
			return qerr
		}
		out, qerr = collect(rows, func(r pgx.Rows) (b domain.Bed, e error) {
			e = r.Scan(&b.ID, &b.GardenID, &b.Name, &b.Crop, &b.Irrigation)
			return
		})
		return qerr
	})
	return out, mapErr(err)
}

func (d *DB) GetBed(ctx context.Context, tenant, gardenID, bedID string) (b domain.Bed, err error) {
	err = d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, garden_id, name, crop, irrigation FROM garden.bed WHERE garden_id = $1 AND id = $2`,
			gardenID, bedID).Scan(&b.ID, &b.GardenID, &b.Name, &b.Crop, &b.Irrigation)
	})
	return b, mapErr(err)
}

func (d *DB) CreateBed(ctx context.Context, tenant string, b domain.Bed) (domain.Bed, error) {
	err := d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO garden.bed (tenant_id, garden_id, id, name, crop, irrigation) VALUES ($1, $2, $3, $4, $5, $6)`,
			tenant, b.GardenID, b.ID, b.Name, b.Crop, string(b.Irrigation))
		return e
	})
	return b, mapErr(err)
}

const nodeCols = `id, garden_id, kind, bed_id, fw_version, last_seen_at`

func scanNode(r pgx.Row) (n domain.Node, err error) {
	err = r.Scan(&n.ID, &n.GardenID, &n.Kind, &n.BedID, &n.FwVersion, &n.LastSeenAt)
	return
}

func (d *DB) ListNodes(ctx context.Context, tenant, gardenID string) (out []domain.Node, err error) {
	err = d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		rows, qerr := tx.Query(ctx, `SELECT `+nodeCols+` FROM garden.node WHERE garden_id = $1 ORDER BY id`, gardenID)
		if qerr != nil {
			return qerr
		}
		out, qerr = collect(rows, func(r pgx.Rows) (domain.Node, error) { return scanNode(r) })
		return qerr
	})
	return out, mapErr(err)
}

func (d *DB) GetNode(ctx context.Context, tenant, gardenID, nodeID string) (n domain.Node, err error) {
	err = d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		var e error
		n, e = scanNode(tx.QueryRow(ctx, `SELECT `+nodeCols+` FROM garden.node WHERE garden_id = $1 AND id = $2`, gardenID, nodeID))
		return e
	})
	return n, mapErr(err)
}

func (d *DB) CreateNode(ctx context.Context, tenant string, n domain.Node) (domain.Node, error) {
	err := d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `INSERT INTO garden.node (tenant_id, garden_id, id, kind, bed_id) VALUES ($1, $2, $3, $4, $5)`,
			tenant, n.GardenID, n.ID, string(n.Kind), n.BedID); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO garden.node_state (tenant_id, garden_id, node_id) VALUES ($1, $2, $3)`, tenant, n.GardenID, n.ID)
		return e
	})
	return n, mapErr(err)
}

// FindUser lê o cadastro de login com a conexão base do serviço (sem papel de tenant): o tenant é
// justamente o que o login descobre.
func (d *DB) FindUser(ctx context.Context, email string) (domain.User, error) {
	var u domain.User
	var role string
	err := d.pool.QueryRow(ctx, `SELECT email, tenant_id, role, password_hash FROM garden.app_user WHERE email = $1`, email).
		Scan(&u.Email, &u.TenantID, &role, &u.PasswordHash)
	u.Role = domain.Role(role)
	return u, mapErr(err)
}

func (d *DB) GetCultivation(ctx context.Context, tenant, gardenID, bedID string) (c domain.Cultivation, err error) {
	err = d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT bed_id, garden_id, crop, stage, stage_progress, planted_on, area_m2, flow_lpm, lat, lon, elevation_m, moisture_threshold_pct
			FROM garden.bed_cultivation WHERE garden_id = $1 AND bed_id = $2`, gardenID, bedID).
			Scan(&c.BedID, &c.GardenID, &c.Crop, &c.Stage, &c.StageProgress, &c.PlantedOn, &c.AreaM2, &c.FlowLpm, &c.Lat, &c.Lon, &c.ElevationM, &c.MoistureThresholdPct)
	})
	return c, mapErr(err)
}

func (d *DB) SaveCultivation(ctx context.Context, tenant string, c domain.Cultivation) error {
	return mapErr(d.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO garden.bed_cultivation (tenant_id, garden_id, bed_id, crop, stage, stage_progress, planted_on, area_m2, flow_lpm, lat, lon, elevation_m, moisture_threshold_pct)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
			ON CONFLICT (tenant_id, garden_id, bed_id) DO UPDATE SET crop = EXCLUDED.crop, stage = EXCLUDED.stage, stage_progress = EXCLUDED.stage_progress,
				planted_on = EXCLUDED.planted_on, area_m2 = EXCLUDED.area_m2, flow_lpm = EXCLUDED.flow_lpm, lat = EXCLUDED.lat, lon = EXCLUDED.lon,
				elevation_m = EXCLUDED.elevation_m, moisture_threshold_pct = EXCLUDED.moisture_threshold_pct, updated_at = now()`,
			tenant, c.GardenID, c.BedID, c.Crop, c.Stage, c.StageProgress, c.PlantedOn, c.AreaM2, c.FlowLpm, c.Lat, c.Lon, c.ElevationM, c.MoistureThresholdPct)
		return e
	}))
}
