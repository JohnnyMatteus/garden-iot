package timescale

import (
	"context"
	"encoding/json"
	"time"

	"github.com/JohnnyMatteus/garden-iot/services/irrigation/application"
)

// Decisions grava a trilha de decisões em garden.irrigation_decision (papel svc_irrigation).
type Decisions struct{ R *Reader }

var _ application.DecisionLog = Decisions{}

func (d Decisions) Record(ctx context.Context, r application.DecisionRecord) (string, error) {
	reasons, err := json.Marshal(r.Reasons)
	if err != nil {
		return "", err
	}
	var id string
	err = d.R.pool.QueryRow(ctx, `INSERT INTO garden.irrigation_decision
		(tenant_id, garden_id, bed_id, node_id, decided_at, kind, reasons, planned_liters, planned_seconds)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8::double precision,0),NULLIF($9::integer,0)) RETURNING id`,
		r.Ref.Tenant, r.Ref.Garden, r.BedID, r.Ref.Node, r.At, string(r.Kind), reasons, r.Liters, int(r.Duration.Seconds())).Scan(&id)
	return id, err
}

func (d Decisions) Complete(ctx context.Context, id string, o application.Outcome, at time.Time) error {
	status := string(o.Status)
	if status != string(application.StatusCompleted) && status != string(application.StatusCompensated) {
		status = "failed"
	}
	_, err := d.R.pool.Exec(ctx, `UPDATE garden.irrigation_decision
		SET status=$2, liters=$3, elapsed_seconds=$4, outcome_reason=NULLIF($5,''), finished_at=$6 WHERE id=$1`,
		id, status, o.Liters, o.Elapsed.Seconds(), o.Reason, at)
	return err
}

// Alerts grava em garden.alert; o nó é o atuador do canteiro, para o alerta aparecer no histórico dele.
type Alerts struct{ R *Reader }

var _ application.AlertSink = Alerts{}

func (a Alerts) Raise(ctx context.Context, al application.Alert) error {
	_, err := a.R.pool.Exec(ctx, `INSERT INTO garden.alert (tenant_id, garden_id, node_id, severity, kind, message, raised_at)
		VALUES ($1, $2,
		  (SELECT n.id FROM garden.node n WHERE n.tenant_id = $1 AND n.garden_id = $2 AND n.bed_id = $3 AND n.kind = 'actuator' ORDER BY n.id LIMIT 1),
		  $4, $5, $6, $7)`,
		al.Tenant, al.Garden, al.Bed, string(al.Severity), al.Rule, al.Message, al.At)
	return err
}
