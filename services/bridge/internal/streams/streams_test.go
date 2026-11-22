package streams_test

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/streams"
)

var (
	key = streams.Key{Tenant: "t", Garden: "h", Node: "n1", Sensor: "air-1", Quantity: "air_temp_c"}
	t0  = time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
)

func sample(at time.Time, v float64) streams.Sample {
	return streams.Sample{Key: key, At: at, Value: v}
}

func TestWindowAggregatesMinMaxAvgStdDevByEventTime(t *testing.T) {
	g := streams.NewAggregator(10 * time.Second)
	assert.Empty(t, g.Add(sample(t0.Add(5*time.Second), 10)))
	assert.Empty(t, g.Add(sample(t0.Add(20*time.Second), 20)))
	assert.Empty(t, g.Add(sample(t0.Add(40*time.Second), 30)))
	closed := g.Add(sample(t0.Add(75*time.Second), 99)) // 12:01:15 > fim 12:01:00 + 10 s
	require.Len(t, closed, 1)
	a := closed[0]
	assert.Equal(t, t0, a.Start)
	assert.Equal(t, 3, a.Count)
	assert.Equal(t, 10.0, a.Min)
	assert.Equal(t, 30.0, a.Max)
	assert.InDelta(t, 20, a.Avg, 1e-9)
	assert.InDelta(t, math.Sqrt(200.0/3), a.StdDev, 1e-9)
}

func TestOutOfOrderWithinGraceStillCounts(t *testing.T) {
	g := streams.NewAggregator(30 * time.Second)
	g.Add(sample(t0.Add(50*time.Second), 1))
	g.Add(sample(t0.Add(70*time.Second), 2)) // relógio de eventos em 12:01:10, janela 12:00 ainda aberta (fecha às 12:01:30)
	g.Add(sample(t0.Add(10*time.Second), 3)) // atrasada, mas dentro da tolerância
	closed := g.Flush(t0.Add(3 * time.Minute))
	require.Len(t, closed, 2)
	assert.Equal(t, 2, closed[0].Count)
	assert.Equal(t, 0, g.Late)
}

func TestLateAfterCloseIsCountedNotReopened(t *testing.T) {
	g := streams.NewAggregator(5 * time.Second)
	g.Add(sample(t0.Add(10*time.Second), 1))
	closed := g.Add(sample(t0.Add(2*time.Minute), 2))
	require.Len(t, closed, 1)
	assert.Empty(t, g.Add(sample(t0.Add(20*time.Second), 9)))
	assert.Equal(t, 1, g.Late)
}

func TestFlushClosesQuietSeries(t *testing.T) {
	g := streams.NewAggregator(10 * time.Second)
	g.Add(sample(t0.Add(5*time.Second), 7))
	assert.Empty(t, g.Flush(t0.Add(30*time.Second)))
	assert.Len(t, g.Flush(t0.Add(71*time.Second)), 1)
}

func window(i int, avg float64) streams.Aggregate {
	return streams.Aggregate{Key: key, Start: t0.Add(time.Duration(i) * time.Minute), Count: 1, Avg: avg}
}

func TestStuckSensorFiresOnceAndRearmsAfterChange(t *testing.T) {
	d := streams.NewDetector()
	d.StuckAfter = 10 * time.Minute
	var got []streams.Anomaly
	for i := 0; i < 15; i++ {
		got = append(got, d.Observe(window(i, 21.5))...)
	}
	require.Len(t, got, 1)
	assert.Equal(t, streams.AnomalyStuck, got[0].Kind)
	assert.GreaterOrEqual(t, got[0].Score, 600.0)

	d.Observe(window(15, 22.0)) // mudou: rearma
	var again []streams.Anomaly
	for i := 16; i < 30; i++ {
		again = append(again, d.Observe(window(i, 22.0))...)
	}
	assert.Len(t, again, 1)
}

func TestDeviationNeedsHistoryThenFiresOnce(t *testing.T) {
	d := streams.NewDetector()
	d.MinWindows = 20
	for i := 0; i < 40; i++ {
		got := d.Observe(window(i, 20+float64(i%2)*0.2)) // oscila pouco
		assert.Empty(t, got)
	}
	jump := d.Observe(window(40, 35))
	require.Len(t, jump, 1)
	assert.Equal(t, streams.AnomalyDeviation, jump[0].Kind)
	assert.Empty(t, d.Observe(window(41, 35)), "o mesmo episódio não dispara de novo")
}

func TestNoDeviationBeforeEnoughWindows(t *testing.T) {
	d := streams.NewDetector()
	for i := 0; i < 5; i++ {
		d.Observe(window(i, 20))
	}
	assert.Empty(t, d.Observe(window(5, 90)))
}
