// Comando streams: telemetria.bruta.v1 → telemetria.normalizada.v1, telemetria.agregada.1m.v1 e telemetria.anomalias.v1
// (design doc, seção 5.2), pelo mesmo tradutor de payload da persistência (ADR 0011).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/twmb/franz-go/pkg/sr"
	"golang.org/x/sync/errgroup"

	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/acl/devicepayload"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/domain"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/infrastructure/config"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/infrastructure/consumer"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/infrastructure/kafka"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/infrastructure/metrics"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/infrastructure/normalizer"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/infrastructure/streamsink"
	"github.com/JohnnyMatteus/garden-iot/services/bridge/internal/streams"
)

// discardDLQ: a persistência já manda para a DLQ o que não decodifica; repetir aqui duplicaria a mensagem.
type discardDLQ struct{ log *slog.Logger }

func (d discardDLQ) PublishRejected(_ context.Context, r domain.Rejected) error {
	d.log.Warn("mensagem não decodificada ignorada pelo stream", "motivo", string(r.Reason), "detalhe", r.Detail)
	return nil
}

func main() {
	if err := run(); err != nil {
		slog.Error("streams encerrou com erro", "erro", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadStreams()
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	_ = level.UnmarshalText([]byte(cfg.LogLevel))
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	reg, err := sr.NewClient(sr.URLs(cfg.SchemaRegistry))
	if err != nil {
		return err
	}
	out, err := kafka.NewClient(cfg.KafkaBrokers)
	if err != nil {
		return err
	}
	defer out.Close()
	sink, err := streamsink.New(ctx, out, reg, streamsink.Topics{Normalized: cfg.Normalized, Aggregated: cfg.Aggregated, Anomalies: cfg.Anomalies})
	if err != nil {
		return err
	}
	in, err := consumer.NewClient(cfg.KafkaBrokers, cfg.Group, cfg.InputTopic)
	if err != nil {
		return err
	}
	defer in.Close()

	prom := metrics.NewStreams()
	acl := normalizer.New(devicepayload.Calibration{SoilDry: cfg.SoilDry, SoilSaturated: cfg.SoilSaturated})
	proc := streams.NewProcessor(acl, sink, prom, cfg.Grace, log)
	loop := consumer.New(in, proc, discardDLQ{log}, cfg.BatchSize, log)

	mux := http.NewServeMux()
	mux.Handle("/metrics", prom.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return loop.Run(gctx) })
	g.Go(func() error {
		t := time.NewTicker(cfg.FlushEvery)
		defer t.Stop()
		for {
			select {
			case <-gctx.Done():
				return nil
			case now := <-t.C:
				proc.Tick(gctx, now)
			}
		}
	})
	g.Go(func() error {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	g.Go(func() error {
		<-gctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	})
	return g.Wait()
}
