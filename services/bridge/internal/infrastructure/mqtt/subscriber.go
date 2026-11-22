// Package mqtt consome a telemetria do EMQX por uma sessão durável de client id fixo, com ack manual.
//
// A assinatura é simples (sem $share): o EMQX 5.8 open source só persiste em disco a sessão
// e as mensagens de assinaturas não compartilhadas (ADR 0013). Por isso existe uma única
// bridge ativa por client id; uma segunda conexão com o mesmo id derruba a primeira.
package mqtt

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
)

// reasonSessionTakenOver é o reason code 0x8E do DISCONNECT que o broker envia à conexão antiga
// quando outra conexão assume o mesmo client id.
const reasonSessionTakenOver = 0x8E

// ErrSessionTakenOver indica que outra bridge conectou com o mesmo client id. A que perdeu a
// sessão encerra em vez de reconectar: disputar a sessão faria as duas se derrubarem sem parar.
var ErrSessionTakenOver = errors.New("sessão MQTT assumida por outra conexão com o mesmo client id: há mais de uma bridge ativa")

// Handler devolve nil quando a mensagem pode ser confirmada ao broker.
type Handler interface {
	Handle(ctx context.Context, topic string, payload []byte) error
}

type Config struct {
	BrokerURL       string
	ClientID        string
	TLS             *tls.Config
	TopicFilter     string
	SessionExpiry   time.Duration
	MaxInFlight     int
	RetryBackoff    time.Duration
	RetryBackoffMax time.Duration
}

type Subscriber struct {
	cfg     Config
	handler Handler
	log     *slog.Logger
	sem     chan struct{}
	ready   chan struct{}
	once    sync.Once
}

func NewSubscriber(cfg Config, h Handler, log *slog.Logger) *Subscriber {
	if cfg.MaxInFlight <= 0 {
		cfg.MaxInFlight = 32
	}
	if cfg.RetryBackoff <= 0 {
		cfg.RetryBackoff = 500 * time.Millisecond
	}
	if cfg.RetryBackoffMax <= 0 {
		cfg.RetryBackoffMax = 10 * time.Second
	}
	return &Subscriber{cfg: cfg, handler: h, log: log, sem: make(chan struct{}, cfg.MaxInFlight), ready: make(chan struct{})}
}

// Run conecta, assina e bloqueia até o contexto ser cancelado.
func (s *Subscriber) Run(ctx context.Context) error {
	u, err := url.Parse(s.cfg.BrokerURL)
	if err != nil {
		return fmt.Errorf("url do broker: %w", err)
	}
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var takenOver atomic.Bool

	cm, err := autopaho.NewConnection(connCtx, autopaho.ClientConfig{
		ServerUrls:                    []*url.URL{u},
		TlsCfg:                        s.cfg.TLS,
		KeepAlive:                     30,
		CleanStartOnInitialConnection: false,
		SessionExpiryInterval:         uint32(s.cfg.SessionExpiry.Seconds()),
		ReconnectBackoff:              func(int) time.Duration { return 2 * time.Second },
		OnConnectionUp: func(cm *autopaho.ConnectionManager, _ *paho.Connack) {
			// a função não pode bloquear, então a assinatura roda em goroutine
			go s.subscribe(connCtx, cm)
		},
		OnConnectionDown: func() bool {
			if takenOver.Load() {
				cancel() // a fila de publicação do autopaho só termina com o contexto cancelado
				return false
			}
			return true
		},
		OnConnectError: func(err error) { s.log.Warn("falha de conexão MQTT", "erro", err) },
		ClientConfig: paho.ClientConfig{
			ClientID:                   s.cfg.ClientID,
			EnableManualAcknowledgment: true,
			OnServerDisconnect: func(d *paho.Disconnect) {
				if d.ReasonCode == reasonSessionTakenOver {
					takenOver.Store(true)
				}
			},
			OnPublishReceived: []func(paho.PublishReceived) (bool, error){
				func(pr paho.PublishReceived) (bool, error) { s.dispatch(connCtx, pr); return true, nil },
			},
			OnClientError: func(err error) { s.log.Error("erro do cliente MQTT", "erro", err) },
		},
	})
	if err != nil {
		return fmt.Errorf("conexão MQTT: %w", err)
	}

	select {
	case <-ctx.Done():
		s.drain()
		<-cm.Done()
		return nil
	case <-cm.Done():
		cancel()
		s.drain()
		if takenOver.Load() {
			return ErrSessionTakenOver
		}
		return errors.New("conexão MQTT encerrada sem pedido de desligamento")
	}
}

// dispatch processa em goroutine limitada; o ack só sai depois de o handler confirmar.
// O cliente reordena os acks, então a conclusão fora de ordem é segura.
func (s *Subscriber) dispatch(ctx context.Context, pr paho.PublishReceived) {
	select {
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		return
	}
	go func() {
		defer func() { <-s.sem }()
		if s.process(ctx, pr.Packet) {
			if err := pr.Client.Ack(pr.Packet); err != nil {
				s.log.Warn("falha ao confirmar mensagem", "erro", err)
			}
		}
	}()
}

// process repete com backoff enquanto o handler falhar; sem ack, o broker reentrega após a reconexão.
func (s *Subscriber) process(ctx context.Context, p *paho.Publish) bool {
	backoff := s.cfg.RetryBackoff
	for {
		err := s.handler.Handle(ctx, p.Topic, p.Payload)
		if err == nil {
			return true
		}
		s.log.Error("falha ao processar, nova tentativa", "topico", p.Topic, "erro", err, "espera", backoff)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, s.cfg.RetryBackoffMax)
	}
}

// drain espera os handlers em andamento terminarem no desligamento.
func (s *Subscriber) drain() {
	for i := 0; i < cap(s.sem); i++ {
		s.sem <- struct{}{}
	}
}

func (s *Subscriber) subscribe(ctx context.Context, cm *autopaho.ConnectionManager) {
	filter := s.cfg.TopicFilter
	ack, err := cm.Subscribe(ctx, &paho.Subscribe{Subscriptions: []paho.SubscribeOptions{{Topic: filter, QoS: 1}}})
	if err != nil {
		s.log.Error("falha ao assinar", "filtro", filter, "erro", err)
		return
	}
	for _, code := range ack.Reasons {
		if code >= 0x80 {
			s.log.Error("assinatura recusada pelo broker", "filtro", filter, "codigo", code)
			return
		}
	}
	s.log.Info("assinatura ativa", "filtro", filter)
	s.once.Do(func() { close(s.ready) })
}

// Ready é fechado quando a primeira assinatura foi aceita pelo broker.
func (s *Subscriber) Ready() <-chan struct{} { return s.ready }
