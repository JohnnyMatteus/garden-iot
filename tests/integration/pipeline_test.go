//go:build integration

package integration_test

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Leitura chega ao banco em menos de 10 s (SLO do design doc, seção 10).
func TestReadingReachesDatabaseWithinSLO(t *testing.T) {
	p := startPipeline(t)
	ops := pool(t, "svc_grafana", pgOpsPwd)
	tenant := randomID("it")

	started := time.Now()
	p.simulate(t, "-tenant", tenant, "-nodes", "1", "-ticks", "1", "-seed", "1").wait(t)

	eventuallyCount(t, ops, tenant, readingsPerBatch, 10*time.Second)
	t.Logf("atraso ponta a ponta: %s", time.Since(started))
}

// 10% de duplicadas e lotes fora de ordem: o banco tem exatamente os 100 lotes distintos.
func TestDuplicatesAndOutOfOrder(t *testing.T) {
	p := startPipeline(t)
	ops := pool(t, "svc_grafana", pgOpsPwd)
	tenant := randomID("it")

	p.simulate(t, "-tenant", tenant, "-nodes", "1", "-ticks", "100", "-speed", "6000",
		"-duplicates", "0.1", "-reorder", "0.1", "-seed", "7").wait(t)

	eventuallyCount(t, ops, tenant, 100*readingsPerBatch, 30*time.Second)
	// espera mais um pouco: duplicadas atrasadas não podem aumentar a contagem
	time.Sleep(3 * time.Second)
	n, err := countReadings(context.Background(), ops, tenant)
	require.NoError(t, err)
	assert.Equal(t, 100*readingsPerBatch, n)
}

func restartEMQX(t *testing.T) {
	t.Helper()
	out, err := exec.Command("docker", "compose", "--project-directory", repoRoot(t), "--profile", "core", "restart", "emqx").CombinedOutput()
	require.NoError(t, err, string(out))
}

// O EMQX reinicia no meio do teste; nenhum lote confirmado se perde.
func TestBrokerRestartLosesNothing(t *testing.T) {
	p := startPipeline(t)
	ops := pool(t, "svc_grafana", pgOpsPwd)
	tenant := randomID("it")

	sim := p.simulate(t, "-tenant", tenant, "-nodes", "3", "-ticks", "100", "-speed", "600", "-seed", "3")
	time.Sleep(2 * time.Second)
	restartEMQX(t)
	sim.wait(t)

	eventuallyCount(t, ops, tenant, 3*100*readingsPerBatch, 60*time.Second)
}

// A bridge está parada quando o EMQX reinicia: o que o simulador publicou nesse intervalo (e foi
// confirmado pelo broker) fica na sessão durável, que sobrevive ao reinício, e chega ao banco quando a
// bridge volta. É o caso que a assinatura compartilhada em memória perdia (ADR 0013).
func TestBrokerRestartWithBridgeStoppedLosesNothing(t *testing.T) {
	p := startPipeline(t)
	ops := pool(t, "svc_grafana", pgOpsPwd)
	tenant := randomID("it")
	want := 3 * 100 * readingsPerBatch

	sim := p.simulate(t, "-tenant", tenant, "-nodes", "3", "-ticks", "100", "-speed", "600", "-seed", "3")
	time.Sleep(2 * time.Second)
	p.bridge.interrupt(t)
	restartEMQX(t)
	sim.wait(t)

	// Sem bridge nada chega ao banco; se tudo já tivesse chegado, o teste não provaria a sessão durável.
	time.Sleep(3 * time.Second)
	n, err := countReadings(context.Background(), ops, tenant)
	require.NoError(t, err)
	require.Less(t, n, want, "o teste exige que parte das leituras ainda esteja só no broker")

	startBridge(t, p.pki, bridgeClientID, bridgeHTTP)
	eventuallyCount(t, ops, tenant, want, 90*time.Second)
}

// Uma segunda bridge com o mesmo client id assume a sessão e a primeira encerra com erro explícito em
// vez de disputar; as mensagens que a primeira não tinha confirmado são entregues à segunda.
func TestSecondBridgeSameClientIDLosesNothing(t *testing.T) {
	p := startPipeline(t)
	ops := pool(t, "svc_grafana", pgOpsPwd)
	tenant := randomID("it")
	second := build(t, "services/bridge", "./cmd/bridge") // compilado antes, para a troca cair no meio da simulação

	sim := p.simulate(t, "-tenant", tenant, "-nodes", "3", "-ticks", "100", "-speed", "600", "-seed", "3")
	time.Sleep(2 * time.Second)
	startBridgeBin(t, second, p.pki, bridgeClientID, "127.0.0.1:19104")
	out, exited := p.bridge.exitedWithin(20 * time.Second)
	require.True(t, exited, "a bridge que perdeu a sessão devia encerrar; saída:\n%s", out)
	assert.Contains(t, out, "assumida por outra conexão")
	assert.NoError(t, p.bridge.err, "a bridge substituída sai com código 0 para o orquestrador não a reiniciar")
	sim.wait(t)

	eventuallyCount(t, ops, tenant, 3*100*readingsPerBatch, 60*time.Second)
}

// Uma segunda bridge com outro client id recebe uma cópia de tudo: o resultado são duplicadas, que a
// gravação idempotente descarta, nunca perda nem linhas a mais.
func TestSecondBridgeOtherClientIDDoesNotDuplicateRows(t *testing.T) {
	p := startPipeline(t)
	ops := pool(t, "svc_grafana", pgOpsPwd)
	tenant := randomID("it")

	// Sessão curta: o id de teste não é reaproveitado e não pode reter mensagens no broker depois.
	startBridge(t, p.pki, bridgeClientID+"-b", "127.0.0.1:19104", "BRIDGE_MQTT_SESSION_EXPIRY=30s")
	time.Sleep(3 * time.Second)
	p.simulate(t, "-tenant", tenant, "-nodes", "3", "-ticks", "50", "-speed", "600", "-seed", "3").wait(t)

	want := 3 * 50 * readingsPerBatch
	eventuallyCount(t, ops, tenant, want, 60*time.Second)
	time.Sleep(3 * time.Second)
	n, err := countReadings(context.Background(), ops, tenant)
	require.NoError(t, err)
	assert.Equal(t, want, n)
}

// Cada tenant só enxerga as próprias leituras (RLS), mesmo com os dois no mesmo pipeline.
func TestTenantIsolation(t *testing.T) {
	p := startPipeline(t)
	ops := pool(t, "svc_grafana", pgOpsPwd)
	owner := pool(t, "garden_owner", pgOwnerPwd)
	a, b := randomID("ita"), randomID("itb")

	for _, tn := range []string{a, b} {
		_, err := owner.Exec(context.Background(), `SELECT telemetry.create_tenant_role($1, 'pw')`, tn)
		require.NoError(t, err)
		p.simulate(t, "-tenant", tn, "-nodes", "2", "-ticks", "3", "-seed", "1").wait(t)
		eventuallyCount(t, ops, tn, 2*3*readingsPerBatch, 15*time.Second)
	}

	asA := pool(t, "tenant_"+a, "pw")
	na, err := countReadings(context.Background(), asA, a)
	require.NoError(t, err)
	assert.Equal(t, 2*3*readingsPerBatch, na)
	nb, err := countReadings(context.Background(), asA, b)
	require.NoError(t, err)
	assert.Zero(t, nb, "tenant A não pode ver leituras do tenant B")
}
