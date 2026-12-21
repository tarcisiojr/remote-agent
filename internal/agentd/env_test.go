package agentd

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

func TestArquivoDeVariaveisQueOShellCarrega(t *testing.T) {
	f := &EnvFile{Path: filepath.Join(t.TempDir(), "plataforma", "env")}
	if err := f.Reset(); err != nil {
		t.Fatalf("sem arquivo anterior: %v", err)
	}
	tricky := "a'b $HOME `x` \"c\"\nlinha"
	for name, value := range map[string]string{"TRICKY": tricky, "OUTRA": "1", "SAI": "x"} {
		if err := f.Set(name, value, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Set("SAI", "", true); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(f.Path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("permissão: %v %v", info, err)
	}
	out, err := exec.Command("sh", "-c", f.LoadCommand()+`; printf '%s|%s|%s' "$TRICKY" "$OUTRA" "${SAI-ausente}"`).Output()
	if err != nil || string(out) != tricky+"|1|ausente" {
		t.Fatalf("shell leu %q: %v", out, err)
	}
	if err := f.Reset(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
		t.Fatal("Reset apaga o arquivo")
	}

	blocked := filepath.Join(t.TempDir(), "arquivo")
	_ = os.WriteFile(blocked, nil, 0o600)
	if err := (&EnvFile{Path: filepath.Join(blocked, "env")}).Set("A", "1", false); err == nil {
		t.Error("sem onde gravar, falha")
	}
	if err := (&EnvFile{Path: filepath.Join(blocked, "env")}).Reset(); err == nil {
		t.Error("caminho impossível, falha")
	}
}

func TestVariavelSalvaChegaEAvisaQuemPediu(t *testing.T) {
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	cfg.Env = &EnvFile{Path: filepath.Join(t.TempDir(), "env")}
	cfg.WaitingFor = func(name string) []string {
		if name == "STRIPE_KEY" {
			return []string{"s1", "sumiu"}
		}
		return nil
	}
	sessions := newFakeSessions("s1")
	startAgentWith(t, srv, cfg, sessions, nil)

	send := func(method, name, body string) int {
		req, _ := http.NewRequest(method, ts.URL+"/v1/sandboxes/sbx-1/env/"+name, strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if status := send(http.MethodPut, "STRIPE_KEY", `{"value":"sk_1"}`); status != http.StatusNoContent {
		t.Fatalf("gravar: %d", status)
	}
	data, _ := os.ReadFile(cfg.Env.Path)
	if !strings.Contains(string(data), "export STRIPE_KEY='sk_1'") {
		t.Fatalf("arquivo: %s", data)
	}
	waitFor(t, func() bool {
		sessions.mu.Lock()
		defer sessions.mu.Unlock()
		return len(sessions.inputs) == 1
	})
	if got := sessions.inputs[0]; !strings.HasPrefix(got, "s1:A pessoa salvou a variável STRIPE_KEY.") || !strings.Contains(got, "set -a; . ") || strings.Contains(got, "sk_1") {
		t.Fatalf("aviso: %q", got)
	}
	// O pior caso escapado em JSON não derruba o canal de controle.
	if status := send(http.MethodPut, "GRANDE", `{"value":"`+strings.Repeat("<", protocol.MaxEnvValue)+`"}`); status != http.StatusNoContent {
		t.Fatalf("valor grande: %d", status)
	}
	if status := send(http.MethodDelete, "STRIPE_KEY", ""); status != http.StatusNoContent {
		t.Fatalf("apagar: %d", status)
	}
	if data, _ := os.ReadFile(cfg.Env.Path); strings.Contains(string(data), "STRIPE_KEY") {
		t.Fatalf("apagada: %s", data)
	}
	time.Sleep(50 * time.Millisecond)
	if len(sessions.inputs) != 1 {
		t.Fatalf("apagar não avisa: %v", sessions.inputs)
	}
}

func TestSemArquivoDeVariaveisRecusa(t *testing.T) {
	srv, ts := startRelay(t)
	startAgentWith(t, srv, testConfig(t, ts), newFakeSessions("s1"), nil)
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/v1/sandboxes/sbx-1/env/A", strings.NewReader(`{"value":"1"}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("sem arquivo: %d", resp.StatusCode)
	}
}
