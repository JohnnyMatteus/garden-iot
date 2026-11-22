package streams

import (
	"math"
	"time"
)

type AnomalyKind string

const (
	AnomalyStuck     AnomalyKind = "stuck"
	AnomalyDeviation AnomalyKind = "deviation"
)

type Anomaly struct {
	Key
	Kind  AnomalyKind
	At    time.Time
	Value float64
	Score float64 // z-score (desvio) ou segundos sem mudar (travado)
}

type series struct {
	mean, variance float64
	n              int
	lastAvg        float64
	sameSince      time.Time
	stuckFired     bool
	devFired       bool
}

// Detector procura sensor travado (média idêntica por StuckAfter) e desvio (z-score da média da janela contra uma
// média e variância móveis exponenciais). Quantidades booleanas e de unidade "bool" ficam de fora (chamador filtra).
type Detector struct {
	StuckAfter time.Duration // padrão 3 h (design doc: "variância zero por horas")
	Alpha      float64       // peso da EWMA
	ZMax       float64
	MinWindows int // janelas antes de o z-score valer

	series map[Key]*series
}

func NewDetector() *Detector {
	return &Detector{StuckAfter: 3 * time.Hour, Alpha: 0.1, ZMax: 4, MinWindows: 30, series: map[Key]*series{}}
}

// Observe recebe cada janela fechada, em ordem de tempo por série, e devolve as anomalias novas (cada episódio dispara uma vez).
func (d *Detector) Observe(a Aggregate) []Anomaly {
	s := d.series[a.Key]
	if s == nil {
		s = &series{lastAvg: a.Avg, sameSince: a.Start, mean: a.Avg}
		d.series[a.Key] = s
		s.n = 1
		return nil
	}
	var out []Anomaly

	// travado: a média não muda entre janelas
	if a.Avg == s.lastAvg {
		if still := a.Start.Add(Window).Sub(s.sameSince); still >= d.StuckAfter && !s.stuckFired {
			s.stuckFired = true
			out = append(out, Anomaly{Key: a.Key, Kind: AnomalyStuck, At: a.Start.Add(Window), Value: a.Avg, Score: still.Seconds()})
		}
	} else {
		s.lastAvg, s.sameSince, s.stuckFired = a.Avg, a.Start, false
	}

	// desvio
	if s.n >= d.MinWindows {
		sd := math.Sqrt(s.variance)
		if sd > 1e-9 {
			z := (a.Avg - s.mean) / sd
			if math.Abs(z) > d.ZMax {
				if !s.devFired {
					s.devFired = true
					out = append(out, Anomaly{Key: a.Key, Kind: AnomalyDeviation, At: a.Start.Add(Window), Value: a.Avg, Score: z})
				}
				// o valor fora da faixa não entra na média móvel: senão um degrau se normaliza sozinho
				return out
			}
			s.devFired = false
		}
	}
	diff := a.Avg - s.mean
	s.mean += d.Alpha * diff
	s.variance = (1 - d.Alpha) * (s.variance + d.Alpha*diff*diff)
	s.n++
	return out
}
