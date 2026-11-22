package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Streams expõe as métricas do processador de streams de domínio.
type Streams struct {
	registry   *prometheus.Registry
	r, a, n, j prometheus.Counter
	late       prometheus.Gauge
}

func NewStreams() *Streams {
	s := &Streams{registry: prometheus.NewRegistry()}
	s.r = prometheus.NewCounter(prometheus.CounterOpts{Name: "streams_readings_published_total", Help: "Leituras normalizadas publicadas."})
	s.a = prometheus.NewCounter(prometheus.CounterOpts{Name: "streams_aggregates_published_total", Help: "Agregados de 1 minuto publicados."})
	s.n = prometheus.NewCounter(prometheus.CounterOpts{Name: "streams_anomalies_published_total", Help: "Anomalias publicadas."})
	s.j = prometheus.NewCounter(prometheus.CounterOpts{Name: "streams_batches_ignored_total", Help: "Lotes que a ACL não converteu (a persistência os manda para a DLQ)."})
	s.late = prometheus.NewGauge(prometheus.GaugeOpts{Name: "streams_late_readings_total", Help: "Leituras que chegaram depois de a janela fechar e ficaram fora do agregado."})
	s.registry.MustRegister(s.r, s.a, s.n, s.j, s.late)
	return s
}

func (s *Streams) Readings(n int)   { s.r.Add(float64(n)) }
func (s *Streams) Aggregates(n int) { s.a.Add(float64(n)) }
func (s *Streams) Anomalies(n int)  { s.n.Add(float64(n)) }
func (s *Streams) Rejected()        { s.j.Inc() }
func (s *Streams) Late(total int)   { s.late.Set(float64(total)) }
func (s *Streams) Handler() http.Handler {
	return promhttp.HandlerFor(s.registry, promhttp.HandlerOpts{})
}
