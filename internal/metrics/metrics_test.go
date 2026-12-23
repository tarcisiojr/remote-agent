package metrics

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/httpwatch"
)

const token = "token-das-metricas"

var quiet = slog.New(slog.DiscardHandler)

// scrape publica o registro numa porta local e devolve o texto da coleta.
func scrape(t *testing.T, r *Registry) string {
	t.Helper()
	addr, err := r.Start(t.Context(), "127.0.0.1:0", "", quiet)
	if err != nil {
		t.Fatal(err)
	}
	status, body := get(t, addr, "/metrics", "")
	if status != http.StatusOK {
		t.Fatalf("coleta: %d %s", status, body)
	}
	return body
}

func get(t *testing.T, addr net.Addr, path, auth string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr.String()+path, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func has(t *testing.T, body string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(body, line+"\n") {
			t.Errorf("falta %q em:\n%s", line, filter(body))
		}
	}
}

func filter(body string) string {
	var out []string
	for line := range strings.Lines(body) {
		if strings.HasPrefix(line, prefix) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "")
}

func TestCadaMedidaMudaComOEvento(t *testing.T) {
	r := New("teste", "1.2.3")
	results := Label{"result", []string{"ok", "error"}}
	c := r.Counter("calls_total", "x", results)
	d := r.Durations("took_seconds", "x", []float64{1, 10}, results)
	value := 1.0
	r.Gauge("now", "x", func() float64 { return value })
	routines := r.Routines("limpeza", "avisos")
	r.Read([]Family{{Name: "read", Help: "x", Labels: []Label{results}}, {Name: "read_total", Help: "x", Total: true}}, func() []Sample {
		return []Sample{{"read", 2, []string{"ok"}}, {"read_total", 7, nil}, {"desconhecida", 1, nil}}
	})
	has(t, scrape(t, r),
		`remote_agents_build_info{component="teste",version="1.2.3"} 1`,
		`remote_agents_calls_total{component="teste",result="error"} 0`, // nasce em zero
		`remote_agents_now{component="teste"} 1`,
		`remote_agents_read{component="teste",result="ok"} 2`,
		`# TYPE remote_agents_read_total counter`,
		`remote_agents_routine_failures_total{component="teste",routine="limpeza"} 0`)

	c.Inc("error")
	d.Observe(2*time.Second, "ok")
	value = 5
	r.start = time.Time{}
	routines.last.WithLabelValues("limpeza").Set(0)
	routines.last.WithLabelValues("avisos").Set(0)
	routines.Done("limpeza", nil)
	routines.Done("avisos", errors.New("x"))
	body := scrape(t, r)
	has(t, body,
		`remote_agents_calls_total{component="teste",result="error"} 1`,
		`remote_agents_took_seconds_bucket{component="teste",result="ok",le="1"} 0`,
		`remote_agents_took_seconds_bucket{component="teste",result="ok",le="10"} 1`,
		`remote_agents_now{component="teste"} 5`,
		`remote_agents_routine_failures_total{component="teste",routine="avisos"} 1`,
		`remote_agents_routine_last_success_timestamp_seconds{component="teste",routine="avisos"} 0`)
	if strings.Contains(body, `last_success_timestamp_seconds{component="teste",routine="limpeza"} 0`) {
		t.Error("a rodada boa não atualizou a hora")
	}
}

// Nenhum caminho leva um valor livre a um rótulo.
func TestRotulosSoAceitamOsValoresDeclarados(t *testing.T) {
	const personal = "ana@example.com"
	r := New("teste", "dev")
	label := Label{"kind", []string{"a"}}
	r.Counter("calls_total", "x", label).Inc(personal)
	r.Durations("took_seconds", "x", []float64{1}, label).Observe(time.Second, personal)
	r.Routines("a").Done(personal, nil)
	r.Read([]Family{{Name: "read", Help: "x", Labels: []Label{label}}}, func() []Sample {
		return []Sample{{"read", 1, []string{personal}}, {"read", 2, []string{"sbx-1"}}}
	})
	observe := r.HTTP()
	observe(httpwatch.Exchange{Method: personal, Route: "/v1/x", Status: 200})
	observe(httpwatch.Exchange{Method: "GET", Status: 404})
	body := scrape(t, r)
	has(t, body,
		`remote_agents_calls_total{component="teste",kind="other"} 1`,
		`remote_agents_read{component="teste",kind="other"} 3`,
		`remote_agents_http_requests_total{component="teste",method="other",route="/v1/x",status="2xx"} 1`,
		`remote_agents_http_requests_total{component="teste",method="GET",route="other",status="4xx"} 1`)
	if strings.Contains(body, personal) || strings.Contains(body, "sbx-1") {
		t.Error("valor livre num rótulo")
	}
}

func TestPedidosHTTP(t *testing.T) {
	r := New("teste", "dev")
	observe := r.HTTP()
	observe(httpwatch.Exchange{Method: "GET", Route: "/a", Status: 503, Took: 2 * time.Second})
	observe(httpwatch.Exchange{Method: "GET", Route: "/ws", Status: 101, Took: time.Hour, Upgraded: true})
	for i := range 2 * maxRoutes {
		observe(httpwatch.Exchange{Method: "GET", Route: fmt.Sprintf("/r/%d", i), Status: 200})
	}
	body := scrape(t, r)
	has(t, body,
		`remote_agents_http_requests_total{component="teste",method="GET",route="/a",status="5xx"} 1`,
		`remote_agents_http_request_duration_seconds_sum{component="teste",method="GET",route="/a"} 2`,
		`remote_agents_http_requests_total{component="teste",method="GET",route="/ws",status="1xx"} 1`)
	if strings.Contains(body, `http_request_duration_seconds_count{component="teste",method="GET",route="/ws"}`) {
		t.Error("a duração do WebSocket é a da conexão: não entra")
	}
	if n := strings.Count(body, "remote_agents_http_requests_total{"); n > maxRoutes+1 {
		t.Errorf("%d séries: as rotas precisam de um teto", n)
	}
}

func TestPortaDesligadaPorPadraoEProtegida(t *testing.T) {
	r := New("teste", "dev")
	if addr, err := r.Start(t.Context(), "", "", quiet); addr != nil || err != nil {
		t.Fatalf("sem endereço não há porta: %v %v", addr, err)
	}
	for _, open := range []string{":0", "0.0.0.0:0", "[::]:0"} {
		if _, err := r.Start(t.Context(), open, "", quiet); !errors.Is(err, ErrOpenAddress) {
			t.Errorf("%s sem token: %v", open, err)
		}
	}
	if _, err := r.Start(t.Context(), "127.0.0.1:0", "curto", quiet); err == nil {
		t.Error("token curto deveria ser recusado")
	}
	if _, err := r.Start(t.Context(), "endereço inválido", "", quiet); err == nil {
		t.Error("endereço inválido deveria ser recusado")
	}

	ctx, cancel := context.WithCancel(context.Background())
	addr, err := r.Start(ctx, ":0", token, quiet)
	if err != nil {
		t.Fatal(err)
	}
	local := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: addr.(*net.TCPAddr).Port}
	for auth, want := range map[string]int{"": 401, "Bearer outro-token-qualquer": 401, "Bearer " + token: 200} {
		if status, body := get(t, local, "/metrics", auth); status != want || want == 401 && strings.Contains(body, prefix) {
			t.Errorf("%q: %d %s", auth, status, body)
		}
	}
	if status, _ := get(t, local, "/", "Bearer "+token); status != http.StatusNotFound {
		t.Errorf("só /metrics responde: %d", status)
	}
	cancel()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if c, err := net.Dial("tcp", local.String()); err != nil {
			return
		} else {
			c.Close()
		}
	}
	t.Error("a porta não fechou com o processo")
}
