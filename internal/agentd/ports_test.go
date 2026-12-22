package agentd

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"remote-agents/internal/protocol"
)

// echoServer responde cada linha com "eco " na frente.
func echoServer(t *testing.T, network, addr string) int {
	t.Helper()
	ln, err := net.Listen(network, addr)
	if err != nil {
		t.Skipf("sem %s: %v", network, err)
	}
	t.Cleanup(func() { ln.Close() })
	port := ln.Addr().(*net.TCPAddr).Port
	if network == "tcp6" {
		// O agentd tenta antes o 127.0.0.1, onde a porta pode ser de outro programa.
		v4, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return echoServer(t, network, addr)
		}
		v4.Close()
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				_, _ = io.WriteString(c, "eco "+line)
			}()
		}
	}()
	return port
}

func TestPreviewChegaAPortaDaSandbox(t *testing.T) {
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	cfg.Ports = func() []int { return []int{5173, 8090} }
	startAgentWith(t, srv, cfg, newFakeSessions("s1"), newFakeSpawner())
	waitFor(t, func() bool { return slices.Equal(srv.Hub().List()[0].Ports, []int{5173, 8090}) })

	for _, network := range []struct{ name, addr string }{{"tcp4", "127.0.0.1:0"}, {"tcp6", "[::1]:0"}} {
		port := echoServer(t, network.name, network.addr)
		ctx := testCtx(t)
		conn, _, err := websocket.Dial(ctx, wsBase(ts)+"/v1/sandboxes/sbx-1/ports/"+strconv.Itoa(port), nil)
		if err != nil {
			t.Fatal(err)
		}
		c := websocket.NetConn(ctx, conn, websocket.MessageBinary)
		_, _ = io.WriteString(c, "oi\n")
		got, err := bufio.NewReader(c).ReadString('\n')
		if err != nil || got != "eco oi\n" {
			t.Fatalf("%s: %q %v", network.name, got, err)
		}
		c.Close()
	}
}

func TestPreviewDePortaFechadaOuInvalida(t *testing.T) {
	srv, ts := startRelay(t)
	startAgent(t, srv, ts, newFakeSpawner())
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	ctx := testCtx(t)
	conn, _, err := websocket.Dial(ctx, wsBase(ts)+"/v1/sandboxes/sbx-1/ports/"+strconv.Itoa(closed), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("porta fechada deveria encerrar o fluxo")
	}
	for path, want := range map[string]int{
		"/v1/sandboxes/sbx-1/ports/0":     http.StatusBadRequest,
		"/v1/sandboxes/sbx-1/ports/x":     http.StatusBadRequest,
		"/v1/sandboxes/sbx-9/ports/80":    http.StatusNotFound,
		"/v1/sandboxes/sbx-1/ports/65536": http.StatusBadRequest,
	} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
}

func TestPortasEmEscuta(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "net"), 0o700)
	header := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	tcp := header +
		"   0: 0100007F:1F9A 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 1\n" + // 8090
		"   1: 00000000:1435 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 2\n" + // 5173
		"   2: 0100007F:1F9A 0100007F:D2F0 01 00000000:00000000 00:00000000 00000000  1000        0 3\n" + // conexão, não escuta
		"   3: lixo\n" +
		"   4: 0100007F:ZZZZ 00000000:0000 0A\n" +
		"   5: 0100007F 00000000:0000 0A\n" +
		"   6: 0B00007F:89F3 00000000:0000 0A\n" + // DNS do Docker (127.0.0.11): o preview não alcança
		"   7: 0A00000A:0050 00000000:0000 0A\n" + // só no IP do pod
		"   8: 0100007F:A5B3 00000000:0000 0A\n" // 42419, sorteada: servidor interno do agente
	tcp6 := header + "   0: 00000000000000000000000001000000:1435 00000000000000000000000000000000:0000 0A 0 0 0 1000 0 4\n" +
		"   1: 00000000000000000000000001000000:0BB8 00000000000000000000000000000000:0000 0A 0 0 0 1000 0 5\n" // 3000
	_ = os.WriteFile(filepath.Join(dir, "net", "tcp"), []byte(tcp), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "net", "tcp6"), []byte(tcp6), 0o600)
	if got := ListeningPorts(dir); !slices.Equal(got, []int{3000, 5173, 8090}) {
		t.Fatalf("portas: %v", got)
	}
	if got := ListeningPorts(t.TempDir()); len(got) != 0 {
		t.Fatalf("sem /proc: %v", got)
	}
	// A faixa efêmera vem do kernel; ilegível, vale a padrão.
	_ = os.MkdirAll(filepath.Join(dir, "sys", "net", "ipv4"), 0o700)
	for content, want := range map[string][]int{"5000\t60999\n": {3000}, "lixo": {3000, 5173, 8090}, "": {3000, 5173, 8090}} {
		_ = os.WriteFile(filepath.Join(dir, "sys", "net", "ipv4", "ip_local_port_range"), []byte(content), 0o600)
		if got := ListeningPorts(dir); !slices.Equal(got, want) {
			t.Fatalf("faixa %q: %v", content, got)
		}
	}
	_ = os.Remove(filepath.Join(dir, "sys", "net", "ipv4", "ip_local_port_range"))
	var many strings.Builder
	many.WriteString(header)
	for p := 1; p <= protocol.MaxPortsReport+5; p++ {
		many.WriteString("   0: 0100007F:" + strings.ToUpper(strconv.FormatInt(int64(p), 16)) + " 00000000:0000 0A\n")
	}
	_ = os.WriteFile(filepath.Join(dir, "net", "tcp"), []byte(many.String()), 0o600)
	if got := ListeningPorts(dir); len(got) != protocol.MaxPortsReport {
		t.Fatalf("limite: %d", len(got))
	}
}
