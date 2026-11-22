//go:build integration

// Testes de segurança do EMQX (M1-06). Exigem `make up` e `make seed`.
package broker_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/paho"
)

var (
	pkiDir   = filepath.Join("..", "..", "pki", "out")
	brokerAt = envOr("EMQX_ADDR", "localhost:8883")
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func tlsConfig(t *testing.T, certBase string) *tls.Config {
	t.Helper()
	ca, err := os.ReadFile(filepath.Join(pkiDir, "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	cfg := &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12}
	if certBase != "" {
		pair, err := tls.LoadX509KeyPair(certBase+".pem", certBase+".key")
		if err != nil {
			t.Fatal(err)
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	return cfg
}

func device(tenant, garden, node string) string {
	return filepath.Join(pkiDir, "devices", fmt.Sprintf("%s-%s-%s", tenant, garden, node))
}

func service(name string) string { return filepath.Join(pkiDir, name) }

// connect abre MQTT 5 sobre mTLS; devolve erro quando o broker recusa em qualquer camada.
func connect(ctx context.Context, t *testing.T, certBase string) (*paho.Client, error) {
	t.Helper()
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", brokerAt, tlsConfig(t, certBase))
	if err != nil {
		return nil, err
	}
	c := paho.NewClient(paho.ClientConfig{Conn: conn})
	ack, err := c.Connect(ctx, &paho.Connect{
		ClientID:   fmt.Sprintf("acltest-%d", time.Now().UnixNano()),
		KeepAlive:  30,
		CleanStart: true,
	})
	if err != nil {
		return nil, err
	}
	if ack.ReasonCode >= 0x80 {
		return nil, fmt.Errorf("connack %#x", ack.ReasonCode)
	}
	return c, nil
}

func mustConnect(ctx context.Context, t *testing.T, certBase string) *paho.Client {
	t.Helper()
	c, err := connect(ctx, t, certBase)
	if err != nil {
		t.Fatalf("conexão com %s: %v", certBase, err)
	}
	t.Cleanup(func() { _ = c.Disconnect(&paho.Disconnect{ReasonCode: 0}) })
	return c
}

// Com deny_action=ignore o broker devolve 0x87 no PUBACK; a queda da conexão também conta como negado.
func publishDenied(ctx context.Context, c *paho.Client, topic string) bool {
	resp, err := c.Publish(ctx, &paho.Publish{Topic: topic, QoS: 1, Payload: []byte(`{}`)})
	return err != nil || resp.ReasonCode >= 0x80
}

func subscribeDenied(ctx context.Context, c *paho.Client, filter string) bool {
	ack, err := c.Subscribe(ctx, &paho.Subscribe{Subscriptions: []paho.SubscribeOptions{{Topic: filter, QoS: 1}}})
	return err != nil || len(ack.Reasons) == 0 || ack.Reasons[0] >= 0x80
}

func provision(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command(filepath.Join("..", "..", "vault", "provision.sh"), args...).CombinedOutput()
	if err != nil {
		t.Fatalf("provision %v: %v\n%s", args, err, out)
	}
}

func ctxFor(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestAnonymousClientIsRefused(t *testing.T) {
	if c, err := connect(ctxFor(t), t, ""); err == nil {
		_ = c.Disconnect(&paho.Disconnect{})
		t.Fatal("conexão sem certificado de cliente foi aceita")
	}
}

func TestNodePublishesOnlyOnItsOwnTopics(t *testing.T) {
	c := mustConnect(ctxFor(t), t, device("demo", "horta-1", "n1"))
	if publishDenied(ctxFor(t), c, "horta/demo/horta-1/n1/telemetria") {
		t.Fatal("publicação no próprio tópico foi negada")
	}
	if !publishDenied(ctxFor(t), c, "horta/demo/horta-1/n2/telemetria") {
		t.Fatal("publicação no tópico de outro nó foi aceita")
	}
}

func TestTenantIsolation(t *testing.T) {
	provision(t, "other", "horta-9", "n1")
	c := mustConnect(ctxFor(t), t, device("other", "horta-9", "n1"))
	if !subscribeDenied(ctxFor(t), c, "horta/demo/#") {
		t.Fatal("assinatura de outro tenant foi aceita")
	}
	if !subscribeDenied(ctxFor(t), c, "horta/#") {
		t.Fatal("assinatura curinga ampla foi aceita")
	}
	if subscribeDenied(ctxFor(t), c, "horta/other/horta-9/n1/cmd") {
		t.Fatal("assinatura do próprio cmd foi negada")
	}
}

func TestBridgeScope(t *testing.T) {
	c := mustConnect(ctxFor(t), t, service("bridge"))
	if subscribeDenied(ctxFor(t), c, "horta/+/+/+/telemetria") {
		t.Fatal("bridge não consegue assinar a telemetria")
	}
	if !publishDenied(ctxFor(t), c, "horta/demo/horta-1/n1/cmd") {
		t.Fatal("bridge publicou em cmd")
	}
}

// A premissa do ADR 0013 é que só a bridge recebe a telemetria: o PUBACK 0x10 do simulador e a
// sessão durável dependem disso. Vale também para a assinatura compartilhada, que o EMQX autoriza
// pelo filtro real.
func TestOnlyBridgeSubscribesToTelemetry(t *testing.T) {
	for _, filter := range []string{"horta/+/+/+/telemetria", "$share/g/horta/+/+/+/telemetria", "horta/demo/horta-1/n1/telemetria"} {
		for _, svc := range []string{"api", "irrigation", "fleet-sim"} {
			c := mustConnect(ctxFor(t), t, service(svc))
			if !subscribeDenied(ctxFor(t), c, filter) {
				t.Errorf("svc:%s assinou %s", svc, filter)
			}
		}
		n := mustConnect(ctxFor(t), t, device("demo", "horta-1", "n1"))
		if !subscribeDenied(ctxFor(t), n, filter) {
			t.Errorf("dispositivo assinou %s", filter)
		}
	}
}

// connectReceiving abre uma sessão em memória (sem Session Expiry) que entrega as publicações recebidas ao canal.
func connectReceiving(ctx context.Context, t *testing.T, certBase string) (*paho.Client, <-chan *paho.Publish) {
	t.Helper()
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", brokerAt, tlsConfig(t, certBase))
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan *paho.Publish, 8)
	c := paho.NewClient(paho.ClientConfig{Conn: conn, OnPublishReceived: []func(paho.PublishReceived) (bool, error){
		func(pr paho.PublishReceived) (bool, error) { got <- pr.Packet; return true, nil },
	}})
	ack, err := c.Connect(ctx, &paho.Connect{ClientID: fmt.Sprintf("acltest-%d", time.Now().UnixNano()), KeepAlive: 30, CleanStart: true})
	if err != nil || ack.ReasonCode >= 0x80 {
		t.Fatalf("conexão com %s: %v %v", certBase, err, ack)
	}
	t.Cleanup(func() { _ = c.Disconnect(&paho.Disconnect{ReasonCode: 0}) })
	return c, got
}

// expect espera a publicação no tópico dado e ignora as demais (retained de outros nós podem chegar antes).
func expect(t *testing.T, got <-chan *paho.Publish, topic string) *paho.Publish {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case p := <-got:
			if p.Topic == topic {
				return p
			}
		case <-deadline:
			t.Fatalf("não chegou publicação em %s", topic)
			return nil
		}
	}
}

// durable_sessions.enable é global no EMQX. API e irrigação conectam sem Session Expiry (sessão em memória,
// emqx_session:choose_impl_candidates), então retained, assinatura e comando com resposta continuam pelo
// caminho normal; este teste prova isso no broker real.
func TestNonDurableClientsKeepRetainedAndRequestResponse(t *testing.T) {
	ctx := ctxFor(t)
	const stateTopic = "horta/demo/horta-1/n1/estado"
	const cmdTopic = "horta/demo/horta-1/n1/cmd"
	const respTopic = "horta/demo/horta-1/n1/cmd/resposta"

	node, nodeGot := connectReceiving(ctx, t, device("demo", "horta-1", "n1"))
	if _, err := node.Publish(ctx, &paho.Publish{Topic: stateTopic, QoS: 1, Retain: true, Payload: []byte(`{"valve":"closed"}`)}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = node.Publish(context.Background(), &paho.Publish{Topic: stateTopic, QoS: 1, Retain: true})
	})
	if ack, err := node.Subscribe(ctx, &paho.Subscribe{Subscriptions: []paho.SubscribeOptions{{Topic: cmdTopic, QoS: 1}}}); err != nil || ack.Reasons[0] >= 0x80 {
		t.Fatalf("nó não assinou o cmd: %v %v", err, ack)
	}

	api, apiGot := connectReceiving(ctx, t, service("api"))
	if ack, err := api.Subscribe(ctx, &paho.Subscribe{Subscriptions: []paho.SubscribeOptions{
		{Topic: "horta/+/+/+/estado", QoS: 1}, {Topic: "horta/+/+/+/cmd/resposta", QoS: 1}}}); err != nil || ack.Reasons[0] >= 0x80 || ack.Reasons[1] >= 0x80 {
		t.Fatalf("api não assinou: %v %v", err, ack)
	}
	if p := expect(t, apiGot, stateTopic); !p.Retain {
		t.Fatalf("retained inesperado: %+v", p)
	}

	if _, err := api.Publish(ctx, &paho.Publish{Topic: cmdTopic, QoS: 1, Payload: []byte(`{"id":"c1"}`),
		Properties: &paho.PublishProperties{CorrelationData: []byte("c1"), ResponseTopic: respTopic}}); err != nil {
		t.Fatal(err)
	}
	cmd := expect(t, nodeGot, cmdTopic)
	if cmd.Properties == nil || string(cmd.Properties.CorrelationData) != "c1" || cmd.Properties.ResponseTopic != respTopic {
		t.Fatalf("propriedades do comando perdidas: %+v", cmd.Properties)
	}
	if _, err := node.Publish(ctx, &paho.Publish{Topic: cmd.Properties.ResponseTopic, QoS: 1, Payload: []byte(`{"accepted":true}`),
		Properties: &paho.PublishProperties{CorrelationData: cmd.Properties.CorrelationData}}); err != nil {
		t.Fatal(err)
	}
	if p := expect(t, apiGot, respTopic); p.Properties == nil || string(p.Properties.CorrelationData) != "c1" {
		t.Fatalf("resposta inesperada: %+v", p)
	}
}

func TestRevokedCertificateIsRefused(t *testing.T) {
	provision(t, "demo", "horta-1", "revogado")
	base := device("demo", "horta-1", "revogado")
	c := mustConnect(ctxFor(t), t, base)
	_ = c.Disconnect(&paho.Disconnect{})

	provision(t, "--revoke", "demo", "horta-1", "revogado")
	// O EMQX atualiza a CRL a cada refresh_interval (1m no ambiente local).
	deadline := time.Now().Add(150 * time.Second)
	for time.Now().Before(deadline) {
		c, err := connect(ctxFor(t), t, base)
		if err != nil {
			return
		}
		_ = c.Disconnect(&paho.Disconnect{})
		time.Sleep(5 * time.Second)
	}
	t.Fatal("certificado revogado continuou sendo aceito")
}
