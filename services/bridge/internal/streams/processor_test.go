package streams_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/domain"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/readings"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/streams"
)

type fakeNorm struct{ bad map[uint64]bool }

func (f fakeNorm) Normalize(b readings.Batch) ([]readings.Reading, error) {
	if f.bad[b.Sequence] {
		return nil, domain.NewInvalid(domain.ReasonSchema, errors.New("ruim"))
	}
	return []readings.Reading{
		{Tenant: b.Tenant, Garden: b.Garden, Node: b.Node, Sensor: "air-1", Kind: "air_temp_c", ReadAt: b.ReadAt, Sequence: b.Sequence, Value: float64(b.Sequence)},
		{Tenant: b.Tenant, Garden: b.Garden, Node: b.Node, Sensor: "water-1", Kind: "water_level_ok", ReadAt: b.ReadAt, Sequence: b.Sequence, Value: 1},
	}, nil
}

type fakeSink struct {
	reads    []readings.Reading
	aggs     []streams.Aggregate
	anoms    []streams.Anomaly
	failAgg  bool
	failRead bool
}

func (s *fakeSink) PublishReadings(_ context.Context, r []readings.Reading) error {
	if s.failRead {
		return errors.New("kafka fora")
	}
	s.reads = append(s.reads, r...)
	return nil
}
func (s *fakeSink) PublishAggregates(_ context.Context, a []streams.Aggregate) error {
	if s.failAgg {
		return errors.New("kafka fora")
	}
	s.aggs = append(s.aggs, a...)
	return nil
}
func (s *fakeSink) PublishAnomalies(_ context.Context, a []streams.Anomaly) error {
	s.anoms = append(s.anoms, a...)
	return nil
}

type nopMetrics struct{ rejected int }

func (nopMetrics) Readings(int)   {}
func (nopMetrics) Aggregates(int) {}
func (nopMetrics) Anomalies(int)  {}
func (m *nopMetrics) Rejected()   { m.rejected++ }
func (nopMetrics) Late(int)       {}

func batch(seq uint64, at time.Time) readings.Batch {
	return readings.Batch{Tenant: "t", Garden: "h", Node: "n1", Sequence: seq, ReadAt: at}
}

func newProc(sink *fakeSink, m *nopMetrics, bad map[uint64]bool) *streams.Processor {
	return streams.NewProcessor(fakeNorm{bad}, sink, m, 5*time.Second, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestNormalizedAndAggregatedFlow(t *testing.T) {
	sink, m := &fakeSink{}, &nopMetrics{}
	p := newProc(sink, m, map[uint64]bool{2: true})
	require.NoError(t, p.Ingest(context.Background(), []readings.Batch{batch(1, t0.Add(5*time.Second)), batch(2, t0.Add(10*time.Second)), batch(3, t0.Add(20*time.Second))}))
	assert.Len(t, sink.reads, 4, "o lote inválido (seq 2) não vira leitura")
	assert.Equal(t, 1, m.rejected)
	assert.Empty(t, sink.aggs, "janela ainda aberta")

	require.NoError(t, p.Ingest(context.Background(), []readings.Batch{batch(9, t0.Add(2*time.Minute))}))
	require.Len(t, sink.aggs, 2, "air_temp_c e water_level_ok da janela 12:00")
}

func TestFailedReadingsPublishDoesNotTouchWindowState(t *testing.T) {
	sink, m := &fakeSink{failRead: true}, &nopMetrics{}
	p := newProc(sink, m, nil)
	err := p.Ingest(context.Background(), []readings.Batch{batch(1, t0.Add(5*time.Second))})
	require.Error(t, err)
	sink.failRead = false
	require.NoError(t, p.Ingest(context.Background(), []readings.Batch{batch(1, t0.Add(5*time.Second))})) // reentrega
	p.Tick(context.Background(), t0.Add(3*time.Minute))
	for _, a := range sink.aggs {
		assert.Equal(t, 1, a.Count, "a reentrega não pode contar a leitura duas vezes")
	}
}

func TestAggregatePublishFailureKeepsPendingWithoutReplayingBatch(t *testing.T) {
	sink, m := &fakeSink{failAgg: true}, &nopMetrics{}
	p := newProc(sink, m, nil)
	require.NoError(t, p.Ingest(context.Background(), []readings.Batch{batch(1, t0.Add(5*time.Second))}))
	require.NoError(t, p.Ingest(context.Background(), []readings.Batch{batch(2, t0.Add(3*time.Minute))}), "falha de agregado não vira erro do lote")
	assert.Empty(t, sink.aggs)
	sink.failAgg = false
	p.Tick(context.Background(), t0.Add(4*time.Minute))
	assert.NotEmpty(t, sink.aggs, "o pendente sai na rodada seguinte")
}

func TestBooleanQuantitiesSkipAnomalyDetector(t *testing.T) {
	sink, m := &fakeSink{}, &nopMetrics{}
	p := newProc(sink, m, nil)
	// 200 minutos de nível "1" idêntico: travado para um sensor analógico, normal para um booleano
	for i := 0; i < 200; i++ {
		require.NoError(t, p.Ingest(context.Background(), []readings.Batch{batch(1, t0.Add(time.Duration(i)*time.Minute))}))
	}
	for _, a := range sink.anoms {
		assert.NotEqual(t, "water_level_ok", a.Quantity)
	}
}
