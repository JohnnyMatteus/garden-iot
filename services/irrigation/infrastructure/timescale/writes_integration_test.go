//go:build integration

package timescale_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/JohnnyMatteus/garden-iot/services/irrigation/application"
	"github.com/JohnnyMatteus/garden-iot/services/irrigation/infrastructure/timescale"
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// Exige `make up`: a trilha gravada pelo papel svc_irrigation é lida pelo tenant dono (RLS) e a rega concluída
// fecha a mesma linha.
func TestDecisionTrailAndAlertsReachTenantRole(t *testing.T) {
	ctx := context.Background()
	host := envOr("TIMESCALEDB_ADDR", "localhost:5432")
	r, err := timescale.NewReader(ctx, "postgres://svc_irrigation:"+envOr("IRRIGATION_DB_PASSWORD", "dev-only-change-me")+"@"+host+"/garden")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ref := application.NodeRef{Tenant: "demo", Garden: "horta-1", Node: "n3"}
	id, err := timescale.Decisions{R: r}.Record(ctx, application.DecisionRecord{Ref: ref, BedID: "canteiro-1", At: time.Now(),
		Kind: application.DecisionIrrigate, Reasons: []string{"teste de integração"}, Liters: 2, Duration: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := (timescale.Decisions{R: r}).Complete(ctx, id, application.Outcome{Status: application.StatusCompleted, Liters: 1.9, Elapsed: time.Minute}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := (timescale.Alerts{R: r}).Raise(ctx, application.Alert{Tenant: "demo", Garden: "horta-1", Bed: "canteiro-1", Rule: "wind",
		Severity: application.SeverityWarning, Message: "teste de integração", At: time.Now()}); err != nil {
		t.Fatal(err)
	}

	tenant, err := pgx.Connect(ctx, "postgres://tenant_demo:dev-only-change-me@"+host+"/garden")
	if err != nil {
		t.Fatal(err)
	}
	defer tenant.Close(ctx)
	var status string
	var liters float64
	if err := tenant.QueryRow(ctx, `SELECT status, liters FROM garden.irrigation_decision WHERE id = $1`, id).Scan(&status, &liters); err != nil {
		t.Fatalf("tenant não leu a própria decisão: %v", err)
	}
	if status != "completed" || liters != 1.9 {
		t.Fatalf("status %s litros %v", status, liters)
	}
	var node string
	if err := tenant.QueryRow(ctx, `SELECT node_id FROM garden.alert WHERE kind = 'wind' AND message = 'teste de integração' ORDER BY raised_at DESC LIMIT 1`).Scan(&node); err != nil || node != "n3" {
		t.Fatalf("alerta sem o nó atuador do canteiro: %q %v", node, err)
	}
	if _, err := tenant.Exec(ctx, `UPDATE garden.irrigation_decision SET status = 'failed' WHERE id = $1`, id); err == nil {
		t.Fatal("tenant não pode alterar decisões")
	}
}
