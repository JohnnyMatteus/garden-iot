//go:build integration

package integration_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/packets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// publishRaw faz um QoS 1 em MQTT 5 pela conexão crua, com o flag DUP escolhido e um packet id que o
// broker nunca viu, e devolve o reason code do PUBACK. O cliente paho não deixa marcar DUP numa primeira
// publicação; o esp-mqtt faz isso ao retransmitir (ADR 0013).
func publishRaw(t *testing.T, pki, topic string, payload []byte, dup bool) byte {
	t.Helper()
	ca, err := os.ReadFile(filepath.Join(pki, "ca.pem"))
	require.NoError(t, err)
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(ca))
	pair, err := tls.LoadX509KeyPair(filepath.Join(pki, "fleet-sim.pem"), filepath.Join(pki, "fleet-sim.key"))
	require.NoError(t, err)
	u, err := url.Parse(mqttURL)
	require.NoError(t, err)
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", u.Host,
		&tls.Config{RootCAs: pool, Certificates: []tls.Certificate{pair}, ServerName: u.Hostname(), MinVersion: tls.VersionTLS12})
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	require.NoError(t, conn.SetDeadline(time.Now().Add(15*time.Second)))

	cp := packets.NewControlPacket(packets.CONNECT)
	cp.Content = &packets.Connect{ProtocolName: "MQTT", ProtocolVersion: 5, KeepAlive: 30, CleanStart: true,
		ClientID: randomID("dup-")}
	_, err = cp.WriteTo(conn)
	require.NoError(t, err)
	ack, err := packets.ReadPacket(conn)
	require.NoError(t, err)
	connack, isConnack := ack.Content.(*packets.Connack)
	require.True(t, isConnack, "esperava CONNACK")
	require.Zero(t, connack.ReasonCode, "CONNACK recusado")

	pub := packets.NewControlPacket(packets.PUBLISH)
	pub.Content = &packets.Publish{Topic: topic, QoS: 1, PacketID: 4242, Duplicate: dup, Payload: payload}
	_, err = pub.WriteTo(conn)
	require.NoError(t, err)
	resp, err := packets.ReadPacket(conn)
	require.NoError(t, err)
	puback, isPuback := resp.Content.(*packets.Puback)
	require.True(t, isPuback, "esperava PUBACK")
	return puback.ReasonCode
}

// Com a bridge parada, uma publicação com DUP=1 de um id nunca visto (o que o esp-mqtt faz ao retransmitir)
// tem de ser aceita e entregue quando a bridge voltar. O EMQX descarta o flag DUP em
// emqx_broker:eval_hook_and_publish (clean_dup) antes de persistir, então o esperado é PUBACK 0x00 e entrega.
// Se este teste falhar, a cadeia "DUP não é persistido e vira 0x10" do ADR 0013 vale de fato e o firmware
// não pode depender de nenhuma retransmissão.
func TestDupPublishWithBridgeStoppedIsStillDelivered(t *testing.T) {
	p := startPipeline(t)
	ops := pool(t, "svc_grafana", pgOpsPwd)
	tenant := randomID("it")
	p.bridge.interrupt(t)

	topic := fmt.Sprintf("horta/%s/horta-1/n1/telemetria", tenant)
	payload := []byte(fmt.Sprintf(`{"fw":"1.0.0","seq":1,"ts":%d,"dropped":0,"r":[{"id":"air-1","k":"air_temp_c","v":23.50}]}`, time.Now().Unix()))
	rc := publishRaw(t, p.pki, topic, payload, true)
	t.Logf("PUBACK com DUP=1, packet id novo e bridge parada: reason code %#x", rc)
	require.Equal(t, byte(0), rc, "o broker respondeu sem sucesso: a publicação com DUP não foi roteada nem persistida")

	startBridge(t, p.pki, bridgeClientID, bridgeHTTP)
	assert.Eventually(t, func() bool {
		n, err := countReadings(context.Background(), ops, tenant)
		return err == nil && n > 0
	}, 60*time.Second, 500*time.Millisecond, "a publicação com DUP=1 não chegou ao banco depois que a bridge voltou")
}
