package agentd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/protocol"
)

const portDialTimeout = 5 * time.Second

// tcpListen é o estado LISTEN em /proc/net/tcp.
const tcpListen = "0A"

// servePort liga o fluxo do Relay a uma porta TCP da sandbox (preview). Os bytes
// passam sem interpretação: HTTP, WebSocket ou o que a aplicação falar.
func (a *Agent) servePort(ctx context.Context, msg protocol.ControlMessage) error {
	conn, err := a.dial(ctx, "/v1/agent/streams/"+msg.StreamID, dialTimeout)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(streamReadLimit)

	if msg.Port == a.cfg.LocalPort {
		conn.Close(websocket.StatusNormalClosure, "porta fechada")
		return fmt.Errorf("a porta %d é do agentd", msg.Port)
	}
	local, err := dialLocal(ctx, msg.Port)
	if err != nil {
		conn.Close(websocket.StatusNormalClosure, "porta fechada")
		return err
	}
	defer local.Close()
	splice(websocket.NetConn(ctx, conn, websocket.MessageBinary), local)
	return nil
}

// dialLocal conecta à porta no IPv4 e, se ela não estiver lá, no IPv6: o Node
// resolve "localhost" para ::1, e o Vite, por exemplo, escuta só nele.
func dialLocal(ctx context.Context, port int) (net.Conn, error) {
	d := net.Dialer{Timeout: portDialTimeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err == nil {
		return conn, nil
	}
	if conn6, err6 := d.DialContext(ctx, "tcp", net.JoinHostPort("::1", strconv.Itoa(port))); err6 == nil {
		return conn6, nil
	}
	return nil, fmt.Errorf("porta %d: %w", port, err)
}

// splice copia nos dois sentidos; quando um lado termina, fecha os dois.
func splice(a, b io.ReadWriteCloser) {
	done := make(chan struct{}, 2)
	copyOne := func(dst, src io.ReadWriteCloser) {
		_, _ = io.Copy(dst, src)
		_ = dst.Close()
		_ = src.Close()
		done <- struct{}{}
	}
	go copyOne(a, b)
	go copyOne(b, a)
	<-done
	<-done
}

// defaultEphemeralStart é o início da faixa de portas aleatórias do Linux.
const defaultEphemeralStart = 32768

// ListeningPorts lê as portas TCP em escuta na rede da sandbox, em ordem. Vazio
// se /proc não estiver disponível (ex.: fora do Linux).
//
// Ficam de fora as portas da faixa efêmera: são as sorteadas pelo sistema, de
// servidores internos (o do próprio Claude Code, o DNS do Docker), não as que a
// pessoa quer abrir. O preview abre qualquer porta; só a lista as omite.
func ListeningPorts(procDir string) []int {
	ephemeral := ephemeralStart(procDir)
	seen := map[int]bool{}
	for _, name := range []string{"tcp", "tcp6"} {
		for _, p := range readListening(filepath.Join(procDir, "net", name)) {
			if p < ephemeral {
				seen[p] = true
			}
		}
	}
	ports := make([]int, 0, len(seen))
	for p := range seen {
		ports = append(ports, p)
	}
	slices.Sort(ports)
	return ports[:min(len(ports), protocol.MaxPortsReport)]
}

// ephemeralStart lê o início da faixa efêmera ("32768\t60999").
func ephemeralStart(procDir string) int {
	data, err := os.ReadFile(filepath.Join(procDir, "sys", "net", "ipv4", "ip_local_port_range"))
	if err != nil {
		return defaultEphemeralStart
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return defaultEphemeralStart
	}
	start, err := strconv.Atoi(fields[0])
	if err != nil || !protocol.ValidPort(start) {
		return defaultEphemeralStart
	}
	return start
}

// readListening lê um arquivo no formato de /proc/net/tcp.
func readListening(path string) []int {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var ports []int
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if port, ok := listeningPort(scanner.Text()); ok {
			ports = append(ports, port)
		}
	}
	return ports
}

// reachable são os endereços locais (em hexadecimal, como em /proc/net/tcp)
// que o preview alcança: ele conecta em 127.0.0.1 e ::1. Ficam de fora, por
// exemplo, o DNS interno do Docker (127.0.0.11) e o que escuta só no IP do pod.
var reachable = map[string]bool{
	"0100007F":                         true, // 127.0.0.1
	"00000000":                         true, // 0.0.0.0
	"00000000000000000000000000000000": true, // ::
	"00000000000000000000000001000000": true, // ::1
	"0000000000000000FFFF00000100007F": true, // ::ffff:127.0.0.1
	"0000000000000000FFFF000000000000": true, // ::ffff:0.0.0.0
}

// listeningPort extrai a porta de uma linha em LISTEN ("0100007F:1F90 ... 0A").
func listeningPort(line string) (int, bool) {
	fields := strings.Fields(line)
	if len(fields) < 4 || fields[3] != tcpListen {
		return 0, false
	}
	addr, hex, ok := strings.Cut(fields[1], ":")
	if !ok || !reachable[strings.ToUpper(addr)] {
		return 0, false
	}
	port, err := strconv.ParseUint(hex, 16, 16)
	if err != nil || !protocol.ValidPort(int(port)) {
		return 0, false
	}
	return int(port), true
}
