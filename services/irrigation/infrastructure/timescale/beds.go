package timescale

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"github.com/JohnnyMatteus/garden-iot/services/irrigation/application"
	"github.com/JohnnyMatteus/garden-iot/services/irrigation/domain/agronomy"
	"github.com/JohnnyMatteus/garden-iot/services/irrigation/domain/safety"
)

// Beds lê o contexto Cultivo (garden.bed, garden.node, garden.bed_cultivation) a cada avaliação, então o que o
// dono altera pela API vale no ciclo seguinte. Canteiro sem cultivo ou sem nó atuador não é irrigado.
type Beds struct {
	R   *Reader
	Log *slog.Logger
}

var _ application.BedSource = (*Beds)(nil)

const bedsQuery = `
SELECT b.tenant_id, b.garden_id, b.id, b.irrigation,
       c.crop, c.stage, c.stage_progress, c.area_m2, c.flow_lpm, c.lat, c.lon, c.elevation_m, c.moisture_threshold_pct,
       (SELECT n.id FROM garden.node n WHERE n.tenant_id = b.tenant_id AND n.garden_id = b.garden_id AND n.bed_id = b.id AND n.kind = 'actuator' ORDER BY n.id LIMIT 1),
       (SELECT n.id FROM garden.node n WHERE n.tenant_id = b.tenant_id AND n.garden_id = b.garden_id AND n.bed_id = b.id AND n.kind = 'sensor' ORDER BY n.id LIMIT 1)
FROM garden.bed b
JOIN garden.bed_cultivation c ON c.tenant_id = b.tenant_id AND c.garden_id = b.garden_id AND c.bed_id = b.id
ORDER BY b.tenant_id, b.garden_id, b.id`

func (s Beds) List(ctx context.Context) ([]application.Bed, error) {
	rows, err := s.R.pool.Query(ctx, bedsQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []application.Bed
	for rows.Next() {
		b, err := s.scan(rows)
		if errors.Is(err, errNoActuator) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

var errNoActuator = errors.New("canteiro sem nó atuador")

func (s Beds) scan(row pgx.Row) (application.Bed, error) {
	var (
		tenant, garden, id, method, crop, stage string
		actuator, sensor                        *string
		b                                       application.Bed
	)
	if err := row.Scan(&tenant, &garden, &id, &method, &crop, &stage, &b.StageProgress, &b.AreaM2, &b.FlowLpm, &b.LatDeg, &b.LonDeg,
		&b.ElevationM, &b.MoistureThresholdPct, &actuator, &sensor); err != nil {
		return b, err
	}
	c, ok := agronomy.Crops[crop]
	if !ok {
		return b, fmt.Errorf("canteiro %s/%s/%s: cultura %q desconhecida", tenant, garden, id, crop)
	}
	b.ID, b.Crop, b.Soil, b.Stage, b.Method = id, c, agronomy.LoamSoil, agronomy.Stage(stage), safety.Method(method)
	if actuator == nil {
		// Sem atuador não há o que comandar; o canteiro continua visível na API, só não é irrigado.
		if s.Log != nil {
			s.Log.Warn("canteiro sem nó atuador, ignorado", "tenant", tenant, "garden", garden, "bed", id)
		}
		return b, errNoActuator
	}
	b.Ref = application.NodeRef{Tenant: tenant, Garden: garden, Node: *actuator}
	if sensor != nil {
		b.SensorNode = *sensor
	}
	return b, nil
}
