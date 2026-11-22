//go:build integration

package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sr"
	"google.golang.org/protobuf/proto"

	agregadav1 "github.com/JohnnyMatteus/garden-iot/contracts/gen/go/telemetria/agregada/v1"
	normalizadav1 "github.com/JohnnyMatteus/garden-iot/contracts/gen/go/telemetria/normalizada/v1"
)

// consumeTopic lê o tópico desde o início, sem grupo, e entrega cada mensagem decodificada ao filtro.
func consumeTopic[M proto.Message](t *testing.T, topic string, newMsg func() M, keep func(M) bool, want int, within time.Duration) []M {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(kafkaAddr), kgo.ConsumeTopics(topic), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	require.NoError(t, err)
	defer cl.Close()
	var got []M
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	for len(got) < want && ctx.Err() == nil {
		fetches := cl.PollFetches(ctx)
		fetches.EachRecord(func(r *kgo.Record) {
			var h sr.ConfluentHeader
			_, rest, err := h.DecodeID(r.Value)
			if err != nil {
				return
			}
			_, rest, err = h.DecodeIndex(rest, 8)
			if err != nil {
				return
			}
			m := newMsg()
			if proto.Unmarshal(rest, m) == nil && keep(m) {
				got = append(got, m)
			}
		})
	}
	return got
}

// A telemetria bruta sai normalizada e agregada em janelas de 1 minuto pelo processador de streams.
func TestDomainStreamsNormalizeAndAggregate(t *testing.T) {
	p := startPipeline(t)
	streamsBin := build(t, "services/bridge", "./cmd/streams")
	start(t, streamsBin, []string{
		"STREAMS_KAFKA_BROKERS=" + kafkaAddr, "STREAMS_SCHEMA_REGISTRY_URL=" + registry, "STREAMS_KAFKA_GROUP=" + randomID("streams-"),
		"STREAMS_HTTP_ADDR=127.0.0.1:19105", "STREAMS_WINDOW_GRACE=2s", "STREAMS_FLUSH_INTERVAL=2s",
	})
	time.Sleep(3 * time.Second)
	tenant := randomID("it")
	const nodes, ticks = 2, 6

	p.simulate(t, "-tenant", tenant, "-nodes", "2", "-ticks", "6", "-speed", "600", "-seed", "5").wait(t)

	mine := func(tn string) bool { return tn == tenant }
	norm := consumeTopic(t, "telemetria.normalizada.v1", func() *normalizadav1.LeituraNormalizada { return &normalizadav1.LeituraNormalizada{} },
		func(m *normalizadav1.LeituraNormalizada) bool { return mine(m.TenantId) }, nodes*ticks*readingsPerBatch, 60*time.Second)
	assert.GreaterOrEqual(t, len(norm), nodes*ticks*readingsPerBatch, "leituras normalizadas")

	aggs := consumeTopic(t, "telemetria.agregada.1m.v1", func() *agregadav1.Agregado1M { return &agregadav1.Agregado1M{} },
		func(m *agregadav1.Agregado1M) bool { return mine(m.TenantId) }, 1, 60*time.Second)
	require.NotEmpty(t, aggs, "nenhuma janela de 1 minuto saiu")
	for _, a := range aggs {
		assert.NotZero(t, a.Count)
		assert.LessOrEqual(t, a.Min, a.Avg+1e-9)
		assert.GreaterOrEqual(t, a.Max, a.Avg-1e-9)
		assert.Zero(t, a.WindowStart.AsTime().Second(), "janela alinhada ao minuto")
	}
}
