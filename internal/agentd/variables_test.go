package agentd

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

// varsPlatform finge a plataforma que resolve as variáveis.
type varsPlatform struct {
	mu     sync.Mutex
	values map[string]string
	status int
	raw    string
	gets   int
}

func (p *varsPlatform) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gets++
	switch {
	case r.Method != http.MethodGet || r.URL.Path != protocol.AgentVariablesPath || r.Header.Get("Authorization") != "Bearer tok":
		w.WriteHeader(http.StatusUnauthorized)
	case p.status != 0:
		w.WriteHeader(p.status)
	case p.raw != "":
		_, _ = w.Write([]byte(p.raw))
	default:
		_ = json.NewEncoder(w).Encode(protocol.Variables{Values: p.values})
	}
}

func (p *varsPlatform) set(status int, values map[string]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.status, p.values = status, values
}

func (p *varsPlatform) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.gets
}

func newVariables(t *testing.T, values map[string]string) (*Variables, *varsPlatform, *strings.Builder) {
	t.Helper()
	p := &varsPlatform{values: values}
	ts := httptest.NewServer(p)
	t.Cleanup(ts.Close)
	logs := &strings.Builder{}
	return &Variables{
		RelayURL: "ws" + strings.TrimPrefix(ts.URL, "http"), Identity: fixedIdentity("tok"), File: &EnvFile{Path: filepath.Join(t.TempDir(), "env")},
		Log: slog.New(slog.NewTextHandler(logs, nil)), Backoff: Backoff{Min: time.Millisecond, Max: 5 * time.Millisecond}, Patience: 100 * time.Millisecond,
	}, p, logs
}

// unset garante que o teste não herda nem deixa a variável.
func unset(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
}

// Ao religar, o container ainda tem o ambiente de quando nasceu.
func TestVariaveisDeAgoraNaPartida(t *testing.T) {
	unset(t, "RA_T_TIME")
	t.Setenv("RA_T_VELHA", "apagada depois")
	t.Setenv("RA_T_TROCADA", "antes")
	t.Setenv("RA_T_CA", "do agentd")
	v, _, _ := newVariables(t, map[string]string{"RA_T_TIME": "1", "RA_T_TROCADA": "agora", "RA_T_CA": "de alguém"})
	v.Initial, v.Keep = []string{"RA_T_VELHA", "RA_T_TROCADA", "RA_T_CA"}, []string{"RA_T_CA"}
	v.Start(t.Context())
	if _, ok := os.LookupEnv("RA_T_VELHA"); ok || os.Getenv("RA_T_TIME") != "1" || os.Getenv("RA_T_TROCADA") != "agora" || os.Getenv("RA_T_CA") != "do agentd" {
		t.Errorf("ambiente: %q", slices.DeleteFunc(os.Environ(), func(e string) bool { return !strings.HasPrefix(e, "RA_T_") }))
	}
	if _, err := os.Stat(v.File.Path); !os.IsNotExist(err) {
		t.Error("na partida, o ambiente basta: nenhum valor precisa ir para o disco")
	}
}

// Uma sessão nova abre num tmux que já tinha o ambiente antigo.
func TestVariavelQueMudaComASandboxLigada(t *testing.T) {
	unset(t, "RA_T_A", "RA_T_B", "RA_T_C")
	v, p, _ := newVariables(t, map[string]string{"RA_T_A": "1", "RA_T_B": "2"})
	v.Start(t.Context())
	old := os.Environ()
	p.set(0, map[string]string{"RA_T_B": "novo 'x'", "RA_T_C": "3"})
	changed, err := v.Refresh(t.Context())
	if err != nil || !slices.Equal(changed, []string{"RA_T_B", "RA_T_C"}) {
		t.Fatalf("%v %v", changed, err)
	}
	cmd := exec.Command("sh", "-c", v.File.Load(`printf '%s|%s|%s' "${RA_T_A-ausente}" "$RA_T_B" "$RA_T_C"`))
	cmd.Env = old
	if out, err := cmd.Output(); err != nil || string(out) != "ausente|novo 'x'|3" {
		t.Errorf("a sessão nova vê %q: %v", out, err)
	}
	if again, err := v.Refresh(t.Context()); err != nil || len(again) != 0 {
		t.Errorf("sem mudança: %v %v", again, err)
	}
	p.set(0, map[string]string{"RA_T_A": "voltou", "RA_T_B": "novo 'x'", "RA_T_C": "3"})
	if _, err := v.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("sh", "-c", v.File.Load(`printf %s "$RA_T_A"`))
	if out, _ := cmd.Output(); string(out) != "voltou" {
		t.Errorf("a que volta: %q", out)
	}
}

func TestSessaoAbreSemOArquivoDeVariaveis(t *testing.T) {
	f := &EnvFile{Path: filepath.Join(t.TempDir(), "não 'há'", "env")}
	if out, err := exec.Command("sh", "-c", f.Load("echo abriu")).CombinedOutput(); err != nil || string(out) != "abriu\n" {
		t.Errorf("%q %v", out, err)
	}
}

// A plataforma fora do ar não impede a sandbox de subir, e a busca continua.
func TestVariaveisComAPlataformaForaDoAr(t *testing.T) {
	unset(t, "RA_T_A")
	v, p, logs := newVariables(t, nil)
	p.set(http.StatusBadGateway, nil)
	began := time.Now()
	v.Start(t.Context())
	if took := time.Since(began); took > 5*time.Second || !strings.Contains(logs.String(), "não carregadas") {
		t.Errorf("esperou %s: %s", took, logs)
	}
	p.set(0, map[string]string{"RA_T_A": "chegou"})
	eventually(t, "a variável não chegou depois", func() bool {
		data, _ := os.ReadFile(v.File.Path)
		return strings.Contains(string(data), "chegou")
	})

	p.set(http.StatusBadGateway, nil)
	if _, err := v.Refresh(t.Context()); err == nil {
		t.Error("a falha chega a quem pediu")
	}
	p.set(0, map[string]string{})
	eventually(t, "a que deixou de valer ficou", func() bool {
		data, _ := os.ReadFile(v.File.Path)
		return strings.Contains(string(data), "unset RA_T_A")
	})
}

func TestVariaveisComRelayAntigo(t *testing.T) {
	v, p, logs := newVariables(t, nil)
	p.set(http.StatusNotFound, nil)
	v.Start(t.Context())
	time.Sleep(30 * time.Millisecond)
	if p.count() != 1 || logs.Len() != 0 {
		t.Errorf("%d pedidos: %s", p.count(), logs)
	}
}

// Uma resposta estranha não muda nada, e o erro não cita o que veio.
func TestVariaveisQueNaoSeEntendem(t *testing.T) {
	t.Setenv("RA_T_A", "minha")
	for name, raw := range map[string]string{
		"nome com shell": `{"values":{"A;rm":"segredo"}}`, "não é JSON": "segredo", "sem valores": `{}`,
	} {
		v, p, _ := newVariables(t, nil)
		v.Initial = []string{"RA_T_A"}
		p.raw = raw
		ctx, cancel := context.WithCancel(t.Context())
		_, err := v.Refresh(ctx)
		cancel()
		if err == nil || strings.Contains(err.Error(), "segredo") || os.Getenv("RA_T_A") != "minha" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Do aviso do control plane ao arquivo: quem pediu a variável fica sabendo.
func TestAvisoDeVariavelNovaPeloRelay(t *testing.T) {
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	cfg.Env = &EnvFile{Path: filepath.Join(t.TempDir(), "env")}
	cfg.WaitingFor = func(name string) []string { return map[string][]string{"STRIPE_KEY": {"s1"}}[name] }
	var mu sync.Mutex
	calls, next := 0, []string(nil)
	fail := false
	cfg.RefreshEnv = func(context.Context) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if fail {
			return nil, context.DeadlineExceeded
		}
		return next, nil
	}
	sessions := newFakeSessions("s1")
	startAgentWith(t, srv, cfg, sessions, nil)
	eventually(t, "ao conectar, busca de novo", func() bool { mu.Lock(); defer mu.Unlock(); return calls == 1 })
	refresh := func() int {
		resp, err := http.Post(ts.URL+"/v1/sandboxes/sbx-1/variables", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	mu.Lock()
	next = []string{"OUTRA", "STRIPE_KEY"}
	mu.Unlock()
	if status := refresh(); status != http.StatusNoContent {
		t.Fatalf("%d", status)
	}
	waitFor(t, func() bool {
		sessions.mu.Lock()
		defer sessions.mu.Unlock()
		return len(sessions.inputs) == 1 && strings.Contains(sessions.inputs[0], "STRIPE_KEY")
	})
	mu.Lock()
	fail = true
	mu.Unlock()
	if status := refresh(); status < 500 {
		t.Errorf("a falha chega a quem avisou: %d", status)
	}
}

func TestSandboxSemBuscaDeVariaveis(t *testing.T) {
	srv, ts := startRelay(t)
	startAgentWith(t, srv, testConfig(t, ts), newFakeSessions("s1"), nil)
	resp, err := http.Post(ts.URL+"/v1/sandboxes/sbx-1/variables", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusConflict || out.Error.Code != "sandbox_outdated" {
		t.Errorf("%d %+v", resp.StatusCode, out)
	}
}
