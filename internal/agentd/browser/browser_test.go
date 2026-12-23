package browser

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

const plenty = 4 << 30

// bench é um navegador imitado com a memória que o teste escolhe.
type bench struct {
	*Browser
	t      *testing.T
	free   atomic.Int64
	opened string
}

func newBench(t *testing.T, change func(*Browser)) *bench {
	t.Helper()
	dir, opened := fakeInstall(t)
	n := &bench{t: t, opened: opened}
	n.free.Store(plenty)
	n.Browser = &Browser{Dir: dir, Proxy: "http://egress:3128", Log: slog.New(slog.DiscardHandler), Watch: 5 * time.Millisecond, Free: func() (int64, bool) { return n.free.Load(), true }}
	if change != nil {
		change(n.Browser)
	}
	t.Cleanup(n.Close)
	return n
}

func (n *bench) do(session string, req protocol.BrowserRequest) (protocol.BrowserReply, error) {
	data, err := n.Answer(n.t.Context(), session, req)
	var out protocol.BrowserReply
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	return out, err
}

func (n *bench) must(session string, req protocol.BrowserRequest) protocol.BrowserReply {
	n.t.Helper()
	out, err := n.do(session, req)
	if err != nil {
		n.t.Fatalf("%+v: %v", req, err)
	}
	return out
}

func (n *bench) open(session, path string) protocol.BrowserReply {
	n.t.Helper()
	return n.must(session, protocol.BrowserRequest{Action: "open", URL: "http://localhost" + path})
}

// refused confere a recusa e o código dela.
func (n *bench) refused(session string, req protocol.BrowserRequest, code, want string) {
	n.t.Helper()
	_, err := n.do(session, req)
	var known *Error
	if !errors.As(err, &known) || known.Code != code || !strings.Contains(err.Error(), want) {
		n.t.Errorf("%+v: %v, esperado %s com %q", req, err, code, want)
	}
}

func (n *bench) running() *process {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.proc
}

func TestInstalled(t *testing.T) {
	t.Parallel()
	dir, _ := fakeInstall(t)
	if !(&Browser{Dir: dir}).Installed() || (&Browser{Dir: t.TempDir()}).Installed() {
		t.Error("só há navegador onde a imagem dele está montada")
	}
}

func TestAbreSemPortaESemOAmbienteDaPessoa(t *testing.T) {
	t.Setenv("SEGREDO_DA_PESSOA", "abc")
	n := newBench(t, nil)
	if out := n.open("s1", "/"); out.Status != 200 || out.Title != "Loja" || out.URL != "http://localhost/" || out.Notices != nil {
		t.Errorf("open = %+v", out)
	}
	data, err := os.ReadFile(n.opened)
	if err != nil {
		t.Fatal(err)
	}
	env, args, _ := strings.Cut(string(data), "\n\n")
	if strings.Contains(env, "SEGREDO_DA_PESSOA") || !strings.Contains(env, "FONTCONFIG_FILE="+n.Dir) {
		t.Errorf("ambiente do navegador: %s", env)
	}
	list := strings.Split(args, "\n")
	for _, want := range []string{
		"--remote-debugging-pipe", "--proxy-server=http://egress:3128", "--proxy-bypass-list=<-loopback>;localhost;127.0.0.1;[::1]",
		"--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE localhost , EXCLUDE 127.0.0.1 , EXCLUDE [::1] , EXCLUDE egress",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
	} {
		if !slices.Contains(list, want) {
			t.Errorf("faltou %s em %s", want, args)
		}
	}
	if strings.Contains(args, "--remote-debugging-port") {
		t.Error("o controle do navegador não pode abrir uma porta")
	}
	profile := n.running().profile
	n.Close()
	if _, err := os.Stat(profile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("o perfil ficou depois de fechar: %v", err)
	}
	n.Close() // fechado, não faz nada
}

// Sem proxy, o navegador não sai: não vira um caminho por fora da lista.
func TestSemProxyNaoSai(t *testing.T) {
	t.Parallel()
	if args := arguments("/tmp/p", ""); !slices.Contains(args, "--proxy-server=http://127.0.0.1:9") {
		t.Errorf("argumentos: %v", args)
	}
}

func TestAcoes(t *testing.T) {
	t.Parallel()
	n := newBench(t, nil)
	n.refused("s1", protocol.BrowserRequest{Action: "read"}, protocol.ErrCodeBrowser, "nenhuma página aberta")
	n.must("s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost/", Width: 390})
	if out := n.must("s1", protocol.BrowserRequest{Action: "read"}); out.Text != "Olá" || len(out.Elements) != 1 {
		t.Errorf("read = %+v", out)
	}
	n.must("s1", protocol.BrowserRequest{Action: "click", Target: "e1"})
	n.must("s1", protocol.BrowserRequest{Action: "type", Target: "#nome", Text: "Ana", Enter: true})
	n.must("s1", protocol.BrowserRequest{Action: "type", Target: "select", Text: "Azul"})
	n.must("s1", protocol.BrowserRequest{Action: "wait", Target: "#ok", Text: "Olá", Seconds: 1})
	n.must("s1", protocol.BrowserRequest{Action: "wait", Seconds: 1})
	n.refused("s1", protocol.BrowserRequest{Action: "wait", Target: "#nunca", Seconds: 1}, protocol.ErrCodeBrowser, "não apareceu em 1 segundos")
	for _, action := range []string{"read", "click", "type"} {
		n.refused("s1", protocol.BrowserRequest{Action: action, Target: "#falta"}, protocol.ErrCodeBrowser, "nenhum elemento")
	}
	n.refused("s1", protocol.BrowserRequest{Action: "click", Target: "#explode"}, protocol.ErrCodeBrowser, "não deixou concluir")
	n.open("s1", "/sem-mundo")
	n.refused("s1", protocol.BrowserRequest{Action: "read"}, protocol.ErrCodeBrowser, "Cannot find context")
}

func TestPaginaQueNaoAbre(t *testing.T) {
	t.Parallel()
	n := newBench(t, nil)
	for path, want := range map[string]string{
		"/baixar": "não baixa arquivos", "/recusada": "proxy de saída recusou", "/fechada": "nada atende", "/quebrada": "net::ERR_ABORTED", "/recusa": "Cannot navigate",
	} {
		n.refused("s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost" + path}, protocol.ErrCodeBrowser, want)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 700*time.Millisecond)
	defer cancel()
	if _, err := n.Answer(ctx, "s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost/lenta"}); err == nil || !strings.Contains(err.Error(), "não respondeu a tempo") {
		t.Errorf("página lenta: %v", err)
	}
	if out := n.must("s1", protocol.BrowserRequest{Action: "logs"}); !slices.Contains(out.Notices, "a página ainda está carregando") {
		t.Errorf("a resposta não avisa que ainda carrega: %+v", out)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := n.Answer(ctx, "s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost/calada"}); err == nil || !strings.Contains(err.Error(), "não respondeu a tempo") {
		t.Errorf("navegador calado: %v", err)
	}
}

func TestRegistrosEAvisos(t *testing.T) {
	t.Parallel()
	n := newBench(t, nil)
	if out := n.open("s1", "/registros"); out.Errors != 4 {
		t.Errorf("erros não lidos = %d", out.Errors)
	}
	out := n.must("s1", protocol.BrowserRequest{Action: "logs"})
	var lines []string
	for _, l := range out.Logs {
		lines = append(lines, l.Kind+" "+l.Text)
	}
	all := strings.Join(lines, "\n")
	for _, want := range []string{"log oi 3 null {vezes: 1} undefined", "error " + strings.Repeat("é", maxLogText) + "…", "error Error: quebrou", "conteúdo misto", "network 404 GET /nada", "network net::ERR_FAILED GET /some"} {
		if !strings.Contains(all, want) {
			t.Errorf("faltou %q em:\n%s", want, all)
		}
	}
	if strings.Contains(all, "/cancelado") || strings.Contains(all, "repetido") {
		t.Errorf("registros demais:\n%s", all)
	}
	if out := n.must("s1", protocol.BrowserRequest{Action: "logs"}); len(out.Logs) != 0 || out.Errors != 0 {
		t.Errorf("os lidos voltaram: %+v", out)
	}
	n.open("s1", "/tagarela")
	if out := n.must("s1", protocol.BrowserRequest{Action: "logs"}); len(out.Logs) != maxLogs || out.Logs[0].Text != "5" {
		t.Errorf("ficam os %d mais novos: %d, de %+v", maxLogs, len(out.Logs), out.Logs[0])
	}
	if out := n.open("s1", "/dialogo"); len(out.Notices) != 1 || !strings.Contains(out.Notices[0], "caixa de diálogo") {
		t.Errorf("diálogo: %+v", out)
	}
	if out := n.open("s1", "/janela"); len(out.Notices) != 1 || !strings.Contains(out.Notices[0], "outra janela") {
		t.Errorf("janela: %+v", out)
	}
	eventually(t, "a janela que a página abriu não foi fechada", func() bool {
		return slices.ContainsFunc(n.must("s1", protocol.BrowserRequest{Action: "logs"}).Logs, func(l protocol.BrowserLog) bool { return l.Text == "janela fechada" })
	})
}

func TestPrint(t *testing.T) {
	t.Parallel()
	n := newBench(t, nil)
	n.open("s1", "/")
	if out := n.must("s1", protocol.BrowserRequest{Action: "screenshot"}); out.ImageType != "image/png" || out.Image[0] != 'p' {
		t.Errorf("print = %s %q", out.ImageType, out.Image)
	}
	if out := n.must("s1", protocol.BrowserRequest{Action: "screenshot", Full: true}); len(out.Notices) != 1 || !strings.Contains(out.Notices[0], "4000") {
		t.Errorf("página alta: %+v", out.Notices)
	}
	n.open("s1", "/pesada")
	if out := n.must("s1", protocol.BrowserRequest{Action: "screenshot"}); out.ImageType != "image/jpeg" {
		t.Errorf("o print pesado devia encolher: %s", out.ImageType)
	}
	n.open("s1", "/enorme")
	n.refused("s1", protocol.BrowserRequest{Action: "screenshot"}, protocol.ErrCodeBrowser, "grande demais")
}

// A resposta que não cabe no canal é cortada, com aviso.
func TestRespostaCabeNoCanal(t *testing.T) {
	t.Parallel()
	n := newBench(t, nil)
	n.open("s1", "/")
	data, err := n.Answer(t.Context(), "s1", protocol.BrowserRequest{Action: "read", Target: "#grande"})
	if err != nil || len(data) > protocol.MaxWorkspaceData || !strings.Contains(string(data), `"truncated":true`) {
		t.Errorf("resposta de %d bytes, %v", len(data), err)
	}
}

func TestCadaSessaoTemAPaginaDela(t *testing.T) {
	t.Parallel()
	n := newBench(t, nil)
	for i, session := range []string{"s1", "s2", "s3", "s4"} {
		n.open(session, "/"+string(rune('a'+i)))
		time.Sleep(2 * time.Millisecond)
	}
	if out := n.must("s1", protocol.BrowserRequest{Action: "logs"}); out.URL != "http://localhost/a" {
		t.Errorf("a página da s1 = %s", out.URL)
	}
	n.open("s5", "/e") // a s2 é a que está parada há mais tempo
	n.refused("s2", protocol.BrowserRequest{Action: "read"}, protocol.ErrCodeBrowser, "nenhuma página aberta")
	n.must("s1", protocol.BrowserRequest{Action: "read"})
}

func TestPaginaQueTrava(t *testing.T) {
	t.Parallel()
	n := newBench(t, nil)
	n.open("s1", "/")
	proc := n.running()
	_, _ = n.do("s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost/trava"})
	n.refused("s1", protocol.BrowserRequest{Action: "read"}, protocol.ErrCodeBrowser, "a página travou")
	n.open("s1", "/")
	if n.running() != proc {
		t.Error("uma página travada não derruba o navegador")
	}
}

func TestNavegadorQueCai(t *testing.T) {
	t.Parallel()
	n := newBench(t, nil)
	n.refused("s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost/cai"}, protocol.ErrCodeBrowser, "o navegador fechou no meio da ação")
	eventually(t, "o navegador que caiu continua em uso", func() bool { return n.running() == nil })
	n.open("s1", "/")
}

func TestSemMemoria(t *testing.T) {
	t.Parallel()
	n := newBench(t, nil)
	n.free.Store(memoryToOpen - 1)
	n.refused("s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost/"}, protocol.ErrCodeBrowserMemory, "precisa de 512 MB livres, e a sandbox tem 511")
	if n.running() != nil {
		t.Fatal("abriu sem memória")
	}
	n.free.Store(plenty)
	n.open("s1", "/")
	n.open("s2", "/")
	n.free.Store(memoryToKeep - 1)
	eventually(t, "o navegador ficou aberto com a memória no fim", func() bool { return n.running() == nil })
	n.free.Store(plenty)
	n.refused("s1", protocol.BrowserRequest{Action: "read"}, protocol.ErrCodeBrowserMemory, "a memória da sandbox estava no fim")
	n.refused("s1", protocol.BrowserRequest{Action: "read"}, protocol.ErrCodeBrowser, "nenhuma página aberta") // o motivo é dito uma vez
	n.open("s2", "/")
}

// A ação em curso quando a memória acaba também diz o porquê.
func TestMemoriaAcabaNoMeioDaAcao(t *testing.T) {
	t.Parallel()
	n := newBench(t, nil)
	n.open("s1", "/")
	time.AfterFunc(100*time.Millisecond, func() { n.free.Store(0) })
	n.refused("s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost/calada"}, protocol.ErrCodeBrowserMemory, "a memória da sandbox estava no fim")
}

func TestFechaSemUso(t *testing.T) {
	t.Parallel()
	n := newBench(t, func(b *Browser) { b.Idle = 50 * time.Millisecond })
	_, _ = n.do("s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost/fechada"})
	eventually(t, "o navegador parado continua aberto", func() bool { return n.running() == nil })
}

func TestNavegadorQueNaoAbre(t *testing.T) {
	n := newBench(t, func(b *Browser) { b.Dir = t.TempDir() })
	n.refused("s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost/"}, protocol.ErrCodeBrowser, "o navegador fechou")
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "nada"))
	eventually(t, "o processo que falhou continua em uso", func() bool { return n.running() == nil })
	n.refused("s1", protocol.BrowserRequest{Action: "open", URL: "http://localhost/"}, protocol.ErrCodeBrowser, "criando o perfil")
}

func TestMemoriaLivre(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		files map[string]string
		want  int64
		ok    bool
	}{
		"cgroup v2": {map[string]string{"sys/fs/cgroup/memory.max": "1000\n", "sys/fs/cgroup/memory.current": "700", "sys/fs/cgroup/memory.stat": "anon 5\ninactive_file 100\n"}, 400, true},
		"cgroup v1": {map[string]string{
			"sys/fs/cgroup/memory/memory.limit_in_bytes": "1000", "sys/fs/cgroup/memory/memory.usage_in_bytes": "900", "sys/fs/cgroup/memory/memory.stat": "total_inactive_file 50",
		}, 150, true},
		"sem limite": {map[string]string{"sys/fs/cgroup/memory.max": "max", "sys/fs/cgroup/memory.current": "700", "proc/meminfo": "MemTotal: 9 kB\nMemAvailable: 2 kB\n"}, 2048, true},
		"v1 sem limite": {map[string]string{
			"sys/fs/cgroup/memory/memory.limit_in_bytes": "9223372036854771712", "sys/fs/cgroup/memory/memory.usage_in_bytes": "9", "proc/meminfo": "MemAvailable: 1 kB",
		}, 1024, true},
		"não dá para saber": {nil, 0, false},
		"meminfo estranho":  {map[string]string{"proc/meminfo": "MemTotal: 9 kB"}, 0, false},
	} {
		root := t.TempDir()
		for path, content := range c.files {
			if err := errors.Join(os.MkdirAll(filepath.Join(root, filepath.Dir(path)), 0o755), os.WriteFile(filepath.Join(root, path), []byte(content), 0o600)); err != nil {
				t.Fatal(err)
			}
		}
		if got, ok := freeMemory(root); got != c.want || ok != c.ok {
			t.Errorf("%s: %d %v", name, got, ok)
		}
	}
	(&Browser{}).free() // a do sistema, onde houver
}
