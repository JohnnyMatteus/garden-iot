// Package streams calcula, a partir das leituras normalizadas, as janelas de 1 minuto e as anomalias
// (design doc, seção 5.2). Só regra de domínio: sem Kafka, sem relógio próprio.
package streams

import (
	"math"
	"sort"
	"time"
)

// Window é a largura da janela, alinhada ao minuto em UTC.
const Window = time.Minute

// Key identifica a série de um sensor.
type Key struct{ Tenant, Garden, Node, Sensor, Quantity string }

// Sample é uma leitura normalizada, reduzida ao que o agregador usa.
type Sample struct {
	Key
	At    time.Time
	Value float64
}

// Aggregate é uma janela fechada.
type Aggregate struct {
	Key
	Start                 time.Time
	Count                 int
	Min, Max, Avg, StdDev float64
}

type acc struct {
	count    int
	min, max float64
	mean, m2 float64 // Welford
}

func (a *acc) add(v float64) {
	if a.count == 0 || v < a.min {
		a.min = v
	}
	if a.count == 0 || v > a.max {
		a.max = v
	}
	a.count++
	d := v - a.mean
	a.mean += d / float64(a.count)
	a.m2 += d * (v - a.mean)
}

// Aggregator agrupa por janela de tempo de evento e fecha a janela quando o relógio de eventos passa do
// fim dela mais a tolerância a atraso (Grace). Leitura que chega depois do fechamento não reabre a
// janela: é contada em Late.
type Aggregator struct {
	Grace time.Duration

	open map[Key]map[time.Time]*acc
	// closedUntil guarda, por série, o fim da última janela emitida.
	closedUntil map[Key]time.Time
	watermark   time.Time
	Late        int
}

func NewAggregator(grace time.Duration) *Aggregator {
	return &Aggregator{Grace: grace, open: map[Key]map[time.Time]*acc{}, closedUntil: map[Key]time.Time{}}
}

// Add soma a leitura e devolve as janelas que o avanço do relógio de eventos fechou.
func (g *Aggregator) Add(s Sample) []Aggregate {
	start := s.At.UTC().Truncate(Window)
	if closed := g.closedUntil[s.Key]; !closed.IsZero() && start.Before(closed) {
		g.Late++
		return g.advance(s.At)
	}
	w := g.open[s.Key]
	if w == nil {
		w = map[time.Time]*acc{}
		g.open[s.Key] = w
	}
	a := w[start]
	if a == nil {
		a = &acc{}
		w[start] = a
	}
	a.add(s.Value)
	return g.advance(s.At)
}

func (g *Aggregator) advance(at time.Time) []Aggregate {
	if at.After(g.watermark) {
		g.watermark = at
	}
	return g.closeBefore(g.watermark.Add(-g.Grace))
}

// Flush fecha as janelas cujo fim mais a tolerância já passou no relógio informado (para séries que ficaram quietas).
func (g *Aggregator) Flush(now time.Time) []Aggregate {
	return g.closeBefore(now.Add(-g.Grace))
}

func (g *Aggregator) closeBefore(limit time.Time) []Aggregate {
	var out []Aggregate
	for k, ws := range g.open {
		for start, a := range ws {
			end := start.Add(Window)
			if end.After(limit) {
				continue
			}
			out = append(out, Aggregate{Key: k, Start: start, Count: a.count, Min: a.min, Max: a.max, Avg: a.mean,
				StdDev: math.Sqrt(a.m2 / float64(a.count))})
			delete(ws, start)
			if end.After(g.closedUntil[k]) {
				g.closedUntil[k] = end
			}
		}
		if len(ws) == 0 {
			delete(g.open, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
}
