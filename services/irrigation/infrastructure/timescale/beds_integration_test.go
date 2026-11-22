//go:build integration

package timescale_test

import (
	"context"
	"os"
	"testing"

	"github.com/JohnnyMatteus/garden-iot/services/irrigation/infrastructure/timescale"
)

// Exige `make up`: o cadastro semeado (50-demo.sql) chega ao planejador com o atuador e o sensor do canteiro.
func TestBedsFromCultivationContext(t *testing.T) {
	host := os.Getenv("TIMESCALEDB_ADDR")
	if host == "" {
		host = "localhost:5432"
	}
	pw := os.Getenv("TELEMETRY_OPS_PASSWORD")
	if pw == "" {
		pw = "dev-only-change-me"
	}
	r, err := timescale.NewReader(context.Background(), "postgres://svc_grafana:"+pw+"@"+host+"/garden")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	beds, err := timescale.Beds{R: r}.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range beds {
		if b.ID == "canteiro-1" && b.Ref.Tenant == "demo" {
			if b.Ref.Node != "n3" || b.ReadingNode() != "n1" || b.Crop.Name != "lettuce" || b.FlowLpm != 4 {
				t.Fatalf("canteiro-1 mal montado: %+v", b)
			}
			return
		}
	}
	t.Fatalf("canteiro-1 do tenant demo não veio do banco: %+v", beds)
}
