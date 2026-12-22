package webhooks

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

const examplesDir = "../../../examples/webhooks"

// tool acha o programa do exemplo. No CI, faltar é erro: um exemplo que ninguém
// executa apodrece em silêncio.
func tool(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil && os.Getenv("CI") != "" {
		t.Fatalf("falta %s para testar os exemplos", name)
	}
	if err != nil {
		t.Skipf("sem %s nesta máquina", name)
	}
	return path
}

// receiver é um exemplo em execução.
type receiver struct {
	url string
	out *syncBuffer
}

func start(t *testing.T, env []string, command string, args ...string) receiver {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	out := &syncBuffer{}
	cmd := exec.Command(command, args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = examplesDir, out, out
	cmd.Env = append(append(os.Environ(), "ADDR="+addr, "PYTHONDONTWRITEBYTECODE=1"), env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	// Com a máquina ocupada, um interpretador leva muitos segundos para subir. O
	// que falha termina antes, e aí não há o que esperar.
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); {
		if conn, err := net.Dial("tcp", addr); err == nil {
			conn.Close()
			return receiver{"http://" + addr, out}
		}
		select {
		case <-done:
			t.Fatalf("%s terminou sem subir: %s", command, out)
		case <-time.After(25 * time.Millisecond):
		}
	}
	t.Fatalf("%s não subiu: %s", command, out)
	return receiver{}
}

// forward põe o exemplo atrás do TLS do destino dos testes, como o proxy de quem
// o usa, e guarda o último pedido que passou.
func (e *env) forward(r receiver) *captured {
	target, _ := url.Parse(r.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	last := &captured{}
	e.gotMu.Lock()
	defer e.gotMu.Unlock()
	e.answer = func(w http.ResponseWriter, req *http.Request) {
		got := e.lastReceived()
		last.set(req.Header.Clone(), got.body)
		req.Body, req.ContentLength = io.NopCloser(strings.NewReader(got.body)), int64(len(got.body))
		proxy.ServeHTTP(w, req)
	}
	return last
}

func (e *env) lastReceived() received {
	e.gotMu.Lock()
	defer e.gotMu.Unlock()
	return e.got[len(e.got)-1]
}

type captured struct {
	mu     sync.Mutex
	header http.Header
	body   string
}

func (c *captured) set(h http.Header, body string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.header, c.body = h, body
}

// resend repete a entrega capturada, com algo mudado.
func (c *captured) resend(t *testing.T, to string, change func(http.Header, *string)) int {
	t.Helper()
	header, body := c.header.Clone(), c.body
	if change != nil {
		change(header, &body)
	}
	req, _ := http.NewRequest(http.MethodPost, to, strings.NewReader(body))
	for _, name := range []string{"webhook-id", "webhook-timestamp", "webhook-signature"} {
		req.Header.Set(name, header.Get(name))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// tampered são os jeitos de forjar uma entrega; secret é o do webhook.
func tampered(t *testing.T, secret string) map[string]func(http.Header, *string) {
	t.Helper()
	at := func(d time.Duration) func(http.Header, *string) {
		return func(h http.Header, body *string) {
			when := time.Now().Add(d)
			signature, err := sign(secret, h.Get("webhook-id"), when, *body)
			if err != nil {
				t.Fatal(err)
			}
			h.Set("webhook-timestamp", strconv.FormatInt(when.Unix(), 10))
			h.Set("webhook-signature", signature)
		}
	}
	return map[string]func(http.Header, *string){
		"corpo mudado":         func(_ http.Header, body *string) { *body = strings.Replace(*body, "sandbox", "sandbax", 1) },
		"outro id":             func(h http.Header, _ *string) { h.Set("webhook-id", "evt-outro") },
		"outro horário":        func(h http.Header, _ *string) { h.Set("webhook-timestamp", strconv.FormatInt(time.Now().Unix()-9, 10)) },
		"sem assinatura":       func(h http.Header, _ *string) { h.Del("webhook-signature") },
		"assinatura estragada": func(h http.Header, _ *string) { h.Set("webhook-signature", "v1,AAAA v1 é") },
		"horário que não é":    func(h http.Header, _ *string) { h.Set("webhook-timestamp", "ontem") },
		"velha, bem assinada":  at(-10 * time.Minute),
		"do futuro":            at(10 * time.Minute),
	}
}

func TestReceptoresDosExemplos(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "receptor")
	if out, err := exec.Command("go", "build", "-o", bin, examplesDir+"/receptor.go").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for name, command := range map[string]func(*testing.T) []string{
		"go":     func(*testing.T) []string { return []string{bin} },
		"node":   func(t *testing.T) []string { return []string{tool(t, "node"), "receptor.mjs"} },
		"python": func(t *testing.T) []string { return []string{tool(t, "python3"), "receptor.py"} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			args := command(t)
			e := setup(t)
			w := e.hook(e.ana, cp.WebhookPersonal)
			r := start(t, []string{"WEBHOOK_SECRET=" + w.Secret}, args[0], args[1:]...)
			last := e.forward(r)
			e.sandbox("sbx-1", e.ana, "")
			e.round()
			d := e.history(w.ID)[0]
			e.check("entregue: "+r.out.String(), d.Status == cp.DeliveryDelivered && d.StatusCode == http.StatusNoContent)
			e.check("tratado", strings.Contains(r.out.String(), "recebido "+d.EventID+" sandbox.created"))
			e.check("a repetida é aceita", last.resend(t, r.url, nil) == http.StatusNoContent)
			for what, change := range tampered(t, w.Secret) {
				if status := last.resend(t, r.url, change); status != http.StatusUnauthorized {
					t.Errorf("%s: %d", what, status)
				}
			}
			e.check("e tratada uma vez só: "+r.out.String(), strings.Count(r.out.String(), "recebido") == 1)

			// O segredo trocado: quem ainda tem o antigo continua recebendo.
			_, err := e.RotateSecret(ctx, e.ana, w.ID)
			e.must(err)
			e.sandbox("sbx-2", e.ana, "")
			e.round()
			e.check("na troca do segredo", e.history(w.ID)[1].Status == cp.DeliveryDelivered)
		})
	}
}

func TestExemploDeShell(t *testing.T) {
	t.Parallel()
	tool(t, "openssl")
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	_, err := e.RotateSecret(ctx, e.ana, w.ID) // duas assinaturas no cabeçalho
	e.must(err)
	e.sandbox("sbx-1", e.ana, "")
	e.round()
	got := e.taken()[0]
	dir := t.TempDir()
	verify := func(h http.Header, body string) (int, string) {
		t.Helper()
		file := filepath.Join(dir, "corpo.json")
		e.must(os.WriteFile(file, []byte(body), 0o600))
		cmd := exec.Command("sh", examplesDir+"/conferir.sh", h.Get("webhook-id"), h.Get("webhook-timestamp"), h.Get("webhook-signature"), file)
		cmd.Env = append(os.Environ(), "WEBHOOK_SECRET="+w.Secret, "SEEN_DIR="+dir+"/vistos")
		out, _ := cmd.CombinedOutput()
		return cmd.ProcessState.ExitCode(), string(out)
	}
	header := http.Header{}
	header.Set("webhook-id", got.id)
	header.Set("webhook-timestamp", got.timestamp)
	header.Set("webhook-signature", got.signature)
	forged := tampered(t, w.Secret)
	forged["id com caminho"] = func(h http.Header, _ *string) { h.Set("webhook-id", "../../x") }
	for what, change := range forged {
		h, body := header.Clone(), got.body
		change(h, &body)
		if code, out := verify(h, body); code != 1 {
			t.Errorf("%s: %d %s", what, code, out)
		}
	}
	code, out := verify(header, got.body)
	e.check("verdadeira: "+out, code == 0 && strings.Contains(out, "recebido "+got.id))
	code, _ = verify(header, got.body)
	e.check("repetida", code == 2)
}

// outside é o chat ou o GitLab dos exemplos completos; falha no primeiro pedido.
func outside(t *testing.T) (string, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if got = append(got, r.URL.Path+" "+string(body)); len(got) == 1 {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string { mu.Lock(); defer mu.Unlock(); return got }
}

func TestExemplosCompletos(t *testing.T) {
	link := cp.Link{Kind: cp.LinkChange, Source: "gitlab", Ref: "!3", Title: "x", URL: "https://git.example.com/acme/api/-/merge_requests/3", State: cp.LinkOpen}
	for name, c := range map[string]struct {
		run  func(t *testing.T, to string) (env, command []string)
		want func(got string) bool
	}{
		"chat": {
			func(t *testing.T, to string) ([]string, []string) {
				return []string{"CHAT_URL=" + to + "/hooks/1"}, []string{tool(t, "node"), "chat.mjs"}
			},
			func(got string) bool {
				path, body, _ := strings.Cut(got, " ")
				var m struct{ Text string }
				return path == "/hooks/1" && json.Unmarshal([]byte(body), &m) == nil && m.Text == "!3 está pronto para revisão (Ana)\n"+link.URL
			},
		},
		"pipeline": {
			func(t *testing.T, to string) ([]string, []string) {
				return []string{"GITLAB_URL=" + to, "PIPELINE_PROJECT=acme/ci", "PIPELINE_TOKEN=token-do-gatilho"}, []string{tool(t, "python3"), "pipeline.py"}
			},
			func(got string) bool {
				path, body, _ := strings.Cut(got, " ")
				form, _ := url.ParseQuery(body)
				return path == "/api/v4/projects/acme/ci/trigger/pipeline" && form.Get("token") == "token-do-gatilho" && form.Get("ref") == "main" && form.Get("variables[CHANGE_URL]") == link.URL
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			to, got := outside(t)
			vars, command := c.run(t, to)
			e := setup(t)
			w := e.hook(e.ana, cp.WebhookPersonal)
			r := start(t, append(vars, "WEBHOOK_SECRET="+w.Secret), command[0], command[1:]...)
			e.forward(r)
			e.sandbox("sbx-1", e.ana, "")
			e.must(e.db.PutLink(ctx, "sbx-1", link))
			e.round()
			e.pass(time.Minute) // o de fora falhou, e a plataforma tenta de novo
			e.round()
			sent := got()
			e.check("fora: "+strings.Join(sent, "\n")+r.out.String(), len(sent) == 2 && c.want(sent[1]))
			for _, d := range e.history(w.ID) {
				e.check("entregue: "+string(d.Type), d.Status == cp.DeliveryDelivered)
			}
			if bytes.Contains([]byte(r.out.String()), []byte(w.Secret)) {
				t.Error("o segredo foi para a saída")
			}
		})
	}
}
