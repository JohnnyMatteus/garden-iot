package config

import (
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"
)

// Streams é a configuração do processador de streams de domínio.
type Streams struct {
	KafkaBrokers   []string      `env:"STREAMS_KAFKA_BROKERS,required" envSeparator:","`
	SchemaRegistry string        `env:"STREAMS_SCHEMA_REGISTRY_URL,required"`
	Group          string        `env:"STREAMS_KAFKA_GROUP" envDefault:"streams-dominio"`
	InputTopic     string        `env:"STREAMS_INPUT_TOPIC" envDefault:"telemetria.bruta.v1"`
	Normalized     string        `env:"STREAMS_NORMALIZED_TOPIC" envDefault:"telemetria.normalizada.v1"`
	Aggregated     string        `env:"STREAMS_AGGREGATED_TOPIC" envDefault:"telemetria.agregada.1m.v1"`
	Anomalies      string        `env:"STREAMS_ANOMALIES_TOPIC" envDefault:"telemetria.anomalias.v1"`
	BatchSize      int           `env:"STREAMS_BATCH_SIZE" envDefault:"500"`
	Grace          time.Duration `env:"STREAMS_WINDOW_GRACE" envDefault:"30s"`
	FlushEvery     time.Duration `env:"STREAMS_FLUSH_INTERVAL" envDefault:"15s"`
	SoilDry        float64       `env:"STREAMS_SOIL_ADC_DRY" envDefault:"3000"`
	SoilSaturated  float64       `env:"STREAMS_SOIL_ADC_SATURATED" envDefault:"1200"`
	HTTPAddr       string        `env:"STREAMS_HTTP_ADDR" envDefault:":9105"`
	LogLevel       string        `env:"STREAMS_LOG_LEVEL" envDefault:"info"`
}

func LoadStreams() (Streams, error) {
	var c Streams
	if err := env.Parse(&c); err != nil {
		return c, fmt.Errorf("configuração: %w", err)
	}
	return c, nil
}
