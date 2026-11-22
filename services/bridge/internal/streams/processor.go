package streams

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/readings"
)

// Normalizer é a ACL do payload de dispositivo (a mesma da persistência).
type Normalizer interface {
	Normalize(b readings.Batch) ([]readings.Reading, error)
}

// Sink publica os três streams de saída.
type Sink interface {
	PublishReadings(ctx context.Context, rows []readings.Reading) error
	PublishAggregates(ctx context.Context, rows []Aggregate) error
	PublishAnomalies(ctx context.Context, rows []Anomaly) error
}

type Metrics interface {
	Readings(n int)
	Aggregates(n int)
	Anomalies(n int)
	Rejected()
	Late(total int)
}

// Processor liga o lote bruto aos streams normalizado, agregado de 1 minuto e de anomalias.
//
// Entrega: a publicação das leituras normalizadas é at-least-once (o offset só é confirmado depois dela; um
// reprocessamento repete mensagens). Agregados e anomalias saem depois, a partir do estado em memória: se a
// publicação falhar eles ficam pendentes e saem na próxima rodada, sem devolver erro (devolver erro repetiria o
// lote e contaria as leituras duas vezes). O estado não sobrevive a um reinício, então a janela em curso pode sair
// parcial; o contrato do Agregado1m diz como o consumidor deve tratar isso.
type Processor struct {
	Normalizer Normalizer
	Sink       Sink
	Metrics    Metrics
	Log        *slog.Logger
	// QuantityIgnoredByDetector: grandezas booleanas não têm média nem desvio com sentido.
	SkipDetector func(quantity string) bool

	mu       sync.Mutex
	agg      *Aggregator
	det      *Detector
	pendAgg  []Aggregate
	pendAnom []Anomaly
}

func NewProcessor(n Normalizer, s Sink, m Metrics, grace time.Duration, log *slog.Logger) *Processor {
	return &Processor{Normalizer: n, Sink: s, Metrics: m, Log: log, agg: NewAggregator(grace), det: NewDetector(),
		SkipDetector: func(q string) bool { return q == "water_level_ok" }}
}

// Ingest implementa o contrato do consumidor Kafka: erro = não confirmar o offset.
func (p *Processor) Ingest(ctx context.Context, batches []readings.Batch) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	var rows []readings.Reading
	for _, b := range batches {
		out, err := p.Normalizer.Normalize(b)
		if err != nil {
			// A persistência já manda o lote inválido para a DLQ; aqui só se conta, para não duplicar a mensagem.
			p.Metrics.Rejected()
			p.Log.Warn("lote ignorado pelo stream", "no", b.Node, "seq", b.Sequence, "erro", err)
			continue
		}
		rows = append(rows, out...)
	}
	if len(rows) > 0 {
		if err := p.Sink.PublishReadings(ctx, rows); err != nil {
			return fmt.Errorf("publicar leituras normalizadas: %w", err)
		}
		p.Metrics.Readings(len(rows))
	}
	for _, r := range rows {
		closed := p.agg.Add(Sample{Key: Key{r.Tenant, r.Garden, r.Node, r.Sensor, r.Kind}, At: r.ReadAt, Value: r.Value})
		p.collect(closed)
	}
	p.Metrics.Late(p.agg.Late)
	p.drain(ctx)
	return nil
}

// Tick fecha as janelas de séries quietas e tenta publicar o que ficou pendente.
func (p *Processor) Tick(ctx context.Context, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.collect(p.agg.Flush(now))
	p.drain(ctx)
}

func (p *Processor) collect(closed []Aggregate) {
	for _, a := range closed {
		p.pendAgg = append(p.pendAgg, a)
		if p.SkipDetector != nil && p.SkipDetector(a.Quantity) {
			continue
		}
		p.pendAnom = append(p.pendAnom, p.det.Observe(a)...)
	}
}

func (p *Processor) drain(ctx context.Context) {
	if len(p.pendAgg) > 0 {
		if err := p.Sink.PublishAggregates(ctx, p.pendAgg); err != nil {
			p.Log.Error("agregados pendentes, nova tentativa na próxima rodada", "n", len(p.pendAgg), "erro", err)
		} else {
			p.Metrics.Aggregates(len(p.pendAgg))
			p.pendAgg = nil
		}
	}
	if len(p.pendAnom) > 0 {
		if err := p.Sink.PublishAnomalies(ctx, p.pendAnom); err != nil {
			p.Log.Error("anomalias pendentes, nova tentativa na próxima rodada", "n", len(p.pendAnom), "erro", err)
		} else {
			p.Metrics.Anomalies(len(p.pendAnom))
			p.pendAnom = nil
		}
	}
}
