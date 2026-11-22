// Package streamsink publica os streams de domínio no Kafka em Protobuf com Schema Registry.
package streamsink

import (
	"context"
	"fmt"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sr"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agregadav1 "github.com/JohnnyMatteus/garden-iot/contracts/gen/go/telemetria/agregada/v1"
	anomaliav1 "github.com/JohnnyMatteus/garden-iot/contracts/gen/go/telemetria/anomalia/v1"
	normalizadav1 "github.com/JohnnyMatteus/garden-iot/contracts/gen/go/telemetria/normalizada/v1"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/readings"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/streams"
)

type Topics struct{ Normalized, Aggregated, Anomalies string }

type Sink struct {
	client *kgo.Client
	serde  sr.Serde
	topics Topics
}

// New liga cada tipo ao schema mais recente do subject <tópico>-value, registrado pelo bootstrap do ambiente
// (infra/kafka/init-schemas.sh) depois da checagem de compatibilidade.
func New(ctx context.Context, client *kgo.Client, reg *sr.Client, t Topics) (*Sink, error) {
	s := &Sink{client: client, topics: t}
	for _, b := range []struct {
		subject string
		sample  proto.Message
	}{
		{t.Normalized + "-value", &normalizadav1.LeituraNormalizada{}},
		{t.Aggregated + "-value", &agregadav1.Agregado1M{}},
		{t.Anomalies + "-value", &anomaliav1.AnomaliaDetectada{}},
	} {
		ss, err := reg.SchemaByVersion(ctx, b.subject, -1)
		if err != nil {
			return nil, fmt.Errorf("schema %q: %w", b.subject, err)
		}
		s.serde.Register(ss.ID, b.sample, sr.EncodeFn(func(v any) ([]byte, error) { return proto.Marshal(v.(proto.Message)) }), sr.Index(0))
	}
	return s, nil
}

func (s *Sink) produce(ctx context.Context, topic string, items []struct {
	key string
	msg proto.Message
}) error {
	recs := make([]*kgo.Record, 0, len(items))
	for _, it := range items {
		v, err := s.serde.Encode(it.msg)
		if err != nil {
			return fmt.Errorf("codificação: %w", err)
		}
		recs = append(recs, &kgo.Record{Topic: topic, Key: []byte(it.key), Value: v})
	}
	return s.client.ProduceSync(ctx, recs...).FirstErr()
}

type keyed = struct {
	key string
	msg proto.Message
}

func seriesKey(k streams.Key) string {
	return k.Tenant + "/" + k.Node + "/" + k.Sensor + "/" + k.Quantity
}

func (s *Sink) PublishReadings(ctx context.Context, rows []readings.Reading) error {
	items := make([]keyed, 0, len(rows))
	for _, r := range rows {
		items = append(items, keyed{r.Node, &normalizadav1.LeituraNormalizada{
			TenantId: r.Tenant, GardenId: r.Garden, NodeId: r.Node, SensorId: r.Sensor, Quantity: r.Kind, Value: r.Value,
			Unit: r.Unit, Quality: r.Quality, ReadAt: timestamppb.New(r.ReadAt), Sequence: r.Sequence,
		}})
	}
	return s.produce(ctx, s.topics.Normalized, items)
}

func (s *Sink) PublishAggregates(ctx context.Context, rows []streams.Aggregate) error {
	items := make([]keyed, 0, len(rows))
	for _, a := range rows {
		items = append(items, keyed{seriesKey(a.Key), &agregadav1.Agregado1M{
			TenantId: a.Tenant, GardenId: a.Garden, NodeId: a.Node, SensorId: a.Sensor, Quantity: a.Quantity,
			WindowStart: timestamppb.New(a.Start), Count: uint32(a.Count), Min: a.Min, Max: a.Max, Avg: a.Avg, Stddev: a.StdDev,
		}})
	}
	return s.produce(ctx, s.topics.Aggregated, items)
}

func (s *Sink) PublishAnomalies(ctx context.Context, rows []streams.Anomaly) error {
	items := make([]keyed, 0, len(rows))
	for _, a := range rows {
		kind := anomaliav1.AnomaliaDetectada_KIND_DEVIATION
		if a.Kind == streams.AnomalyStuck {
			kind = anomaliav1.AnomaliaDetectada_KIND_SENSOR_STUCK
		}
		items = append(items, keyed{seriesKey(a.Key), &anomaliav1.AnomaliaDetectada{
			TenantId: a.Tenant, GardenId: a.Garden, NodeId: a.Node, SensorId: a.Sensor, Quantity: a.Quantity,
			Kind: kind, DetectedAt: timestamppb.New(a.At), Value: a.Value, Score: a.Score,
		}})
	}
	return s.produce(ctx, s.topics.Anomalies, items)
}
