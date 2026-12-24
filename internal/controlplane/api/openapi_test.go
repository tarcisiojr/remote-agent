package api

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/health"
	"remote-agents/internal/controlplane/memstore"
)

var update = flag.Bool("update", false, "regrava docs/api/openapi.json")

const specFile = "../../../docs/api/openapi.json"

// everyRoute é a tabela de uma instalação com tudo ligado.
func everyRoute(t *testing.T) []route {
	t.Helper()
	srv, _ := fullServer(t)
	srv.Handler()
	return srv.table
}

// fullServer tem todas as rotas. As das extensões não têm serviço por trás.
func fullServer(t *testing.T) (*Server, *memstore.Store) {
	t.Helper()
	store := memstore.New()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Config{PublicURL: "/"}, testServices(cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}}, store, nil, nil), auth.NewDev("/"), &fakeRelay{}, log,
		Themes{}, AgentTools{}, &Integrations{}, &AutomationRoutes{}, &LoginRoutes{}, &NetworkRoutes{}, &ImageRoutes{}, &NotificationRoutes{}, &VariableRoutes{}, &MCPServerRoutes{}, &ChatRoutes{},
		HealthRoutes{Checker: &health.Checker{}})
	return srv, store
}

// sourceRoutes são as rotas escritas no código, para achar a que escapou da tabela.
func sourceRoutes(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob("*.go")
	literal := regexp.MustCompile(`"((?:GET|POST|PUT|PATCH|DELETE) /api/v1/[^"]+)"`)
	out := []string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, _ := os.ReadFile(f)
		for _, m := range literal.FindAllStringSubmatch(string(src), -1) {
			out = append(out, m[1])
		}
		// Fora da tabela, ninguém saberia quem entra na rota.
		if regexp.MustCompile(`mux\.Handle(Func)?\("[A-Z]+ /api/v1/`).Match(src) {
			t.Errorf("%s registra uma rota de /api/v1 fora de s.routes", f)
		}
	}
	return out
}

func TestTodaRotaEstaNaTabela(t *testing.T) {
	table := everyRoute(t)
	known := []string{}
	for _, rt := range table {
		if slices.Contains(known, rt.pattern) {
			t.Errorf("%s aparece duas vezes", rt.pattern)
		}
		known = append(known, rt.pattern)
		if rt.summary == "" {
			t.Errorf("%s não tem resumo", rt.pattern)
		}
		body := rt.body != nil || rt.bodyMedia != ""
		if body && (rt.method() == http.MethodGet || rt.method() == http.MethodDelete) || rt.list != nil && rt.out == nil {
			t.Errorf("%s: declaração incoerente", rt.pattern)
		}
	}
	registered = known
	for _, pattern := range sourceRoutes(t) {
		if !slices.Contains(known, pattern) {
			t.Errorf("%s está no código e não na tabela", pattern)
		}
	}
}

// O arquivo versionado é o que o código gera: `make openapi` o regrava.
func TestEspecificacaoEmDia(t *testing.T) {
	doc, err := openAPI(everyRoute(t))
	if err != nil {
		t.Fatal(err)
	}
	doc = append(doc, '\n')
	if *update {
		if err := os.WriteFile(specFile, doc, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := os.ReadFile(specFile)
	if err != nil || !bytes.Equal(saved, doc) {
		t.Errorf("docs/api/openapi.json está desatualizado; rode `make openapi` (%v)", err)
	}
}

// testdata/openapi-3.1-schema.json é o esquema oficial, de
// https://spec.openapis.org/oas/3.1/schema/2022-10-07.
func TestEspecificacaoValidaEm31(t *testing.T) {
	raw, err := os.ReadFile("testdata/openapi-3.1-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var official jsonschema.Schema
	if err := json.Unmarshal(raw, &official); err != nil {
		t.Fatal(err)
	}
	resolved, err := official.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := openAPI(everyRoute(t))
	if err != nil {
		t.Fatal(err)
	}
	var instance map[string]any
	_ = json.Unmarshal(doc, &instance)
	if err := resolved.Validate(instance); err != nil {
		t.Error(err)
	}
	// O esquema oficial não segue as referências nem conhece os operationId.
	defs := instance["components"].(map[string]any)
	for _, m := range regexp.MustCompile(`"\$ref": "#/components/(\w+)/(\w+)"`).FindAllStringSubmatch(string(doc), -1) {
		if defs[m[1]].(map[string]any)[m[2]] == nil {
			t.Errorf("referência quebrada: %s", m[0])
		}
	}
	ids := map[string]bool{}
	for _, m := range regexp.MustCompile(`"operationId": "(\w+)"`).FindAllStringSubmatch(string(doc), -1) {
		if ids[m[1]] {
			t.Errorf("operationId repetido: %s", m[1])
		}
		ids[m[1]] = true
	}
	delete(instance, "info")
	if resolved.Validate(instance) == nil {
		t.Error("um documento sem info deveria ser recusado: o teste não está conferindo nada")
	}
}

// Dois tipos com o mesmo nome de componente esconderiam um ao outro.
func TestNomesDosComponentes(t *testing.T) {
	owner := map[string]reflect.Type{}
	var walk func(reflect.Type)
	walk = func(typ reflect.Type) {
		for _, st := range structsIn(typ) {
			name := componentName(st, false)
			if owner[name] == st {
				continue
			}
			if owner[name] != nil {
				t.Errorf("%s é %s e %s", name, owner[name], st)
			}
			owner[name] = st
			for _, inner := range fieldStructs(st) {
				walk(inner)
			}
		}
	}
	for _, rt := range everyRoute(t) {
		for _, v := range []any{rt.body, rt.out, rt.orOut} {
			if v != nil {
				walk(reflect.TypeOf(v))
			}
		}
	}
	if len(owner) < 30 {
		t.Errorf("só %d tipos vistos", len(owner))
	}
}

// answered são as rotas que responderam com sucesso, sob contrato, em algum teste.
var answered sync.Map

// unanswered são as que nenhum teste daqui faz responder como de verdade.
var unanswered = []string{
	"DELETE /api/v1/sandboxes/{id}/sessions/{name}",       // quem responde é o Relay
	"GET /api/v1/editor/connect",                          // WebSocket
	"GET /api/v1/sandboxes/{id}/sessions/{name}/terminal", // WebSocket
	"GET /api/v1/shared-sessions/{id}/control",            // WebSocket
	"GET /api/v1/shared-sessions/{id}/terminal",           // WebSocket
	"POST /api/v1/sandboxes/{id}/uploads",                 // quem responde é o Relay
}

// TestMain cobra, com a suíte inteira, que toda rota tenha tido uma resposta
// conferida com a especificação.
func TestMain(m *testing.M) {
	flag.Parse()
	code := m.Run()
	filter := flag.Lookup("test.run").Value.String() + flag.Lookup("test.skip").Value.String() + flag.Lookup("test.list").Value.String()
	if code == 0 && filter == "" {
		for _, rt := range registered {
			_, ok := answered.Load(rt)
			if !ok && !slices.Contains(unanswered, rt) {
				fmt.Println("nenhum teste confere a resposta de", rt)
				code = 1
			}
		}
	}
	os.Exit(code)
}

// registered são as rotas da tabela completa, anotadas por TestTodaRotaEstaNaTabela.
var registered []string

// contract confere cada pedido e resposta dos testes da API com o que a
// especificação diz da rota.
type contract struct {
	t      *testing.T
	next   http.Handler
	match  *http.ServeMux
	routes map[string]route
	mu     sync.Mutex
	cache  map[string]*jsonschema.Resolved
}

// handler é o Handler do servidor, sob contrato.
func handler(t *testing.T, srv *Server) http.Handler {
	t.Helper()
	c := &contract{t: t, next: srv.Handler(), match: http.NewServeMux(), routes: map[string]route{}, cache: map[string]*jsonschema.Resolved{}}
	for _, rt := range srv.table {
		c.routes[rt.pattern] = rt
		c.match.HandleFunc(rt.pattern, func(http.ResponseWriter, *http.Request) {})
	}
	return c
}

// streamed marca o pedido de um teste que precisa da resposta enquanto ela sai: conferi-la
// exige guardá-la inteira.
const streamed = "X-Teste-Em-Fluxo"

func (c *contract) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, pattern := c.match.Handler(r)
	rt, ok := c.routes[pattern]
	if !ok || isWebSocket(r) || r.Header.Get(streamed) != "" {
		c.next.ServeHTTP(w, r)
		return
	}
	sent, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(sent))
	rec := httptest.NewRecorder()
	c.next.ServeHTTP(rec, r)
	c.check(rt, r, sent, rec)
	for name, values := range rec.Header() {
		w.Header()[name] = values
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

func (c *contract) check(rt route, r *http.Request, sent []byte, rec *httptest.ResponseRecorder) {
	body := rec.Body.Bytes()
	if rec.Code >= 400 {
		// O Relay e o preview de mentira não respondem como os de verdade.
		relayed := strings.Contains(rt.path(), "/uploads") || strings.Contains(rt.path(), "/sessions/{name}")
		if !rt.ownLogin && !relayed && rec.Header().Get("Content-Type") == jsonMedia {
			c.valid(rt, "recusa", errorBody{}, body)
		}
		return
	}
	if rec.Code != rt.success() {
		c.t.Errorf("%s respondeu %d, e a especificação diz %d", rt.pattern, rec.Code, rt.success())
	}
	if rt.body != nil {
		c.valid(rt, "pedido", nil, sent)
	}
	switch {
	case rt.out == nil && rt.media == "" && !rt.ownLogin:
		if len(bytes.TrimSpace(body)) > 0 {
			c.t.Errorf("%s respondeu um corpo que a especificação não diz: %s", rt.pattern, body)
		}
	case rt.out != nil && r.URL.Query().Has(paramFields):
		c.valid(rt, "resposta parcial", nil, body)
	case rt.out != nil:
		c.valid(rt, "resposta", nil, body)
	}
	answered.Store(rt.pattern, true)
}

// valid confere o JSON com o esquema, recusando até o campo a mais.
func (c *contract) valid(rt route, what string, fixed any, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := rt.pattern + what
	resolved := c.cache[key]
	if resolved == nil {
		set := newSchemas("#/$defs/")
		var schema *jsonschema.Schema
		var err error
		switch {
		case fixed != nil:
			schema, err = set.of(fixed, false)
		case what == "pedido":
			var described object
			if described, err = set.body(rt); err == nil {
				schema = described["content"].(object)[jsonMedia].(object)["schema"].(*jsonschema.Schema)
			}
		default:
			schema, err = set.output(rt)
			if what == "resposta parcial" && err == nil {
				schema.Properties["results"].Items = partial(rt.list)
			}
		}
		if err != nil {
			c.t.Errorf("%s, %s: %v", rt.pattern, what, err)
			return
		}
		for _, d := range set.defs {
			d.AdditionalProperties = &jsonschema.Schema{Not: &jsonschema.Schema{}}
		}
		root := &jsonschema.Schema{Defs: set.defs, AllOf: []*jsonschema.Schema{schema}}
		if resolved, err = root.Resolve(nil); err != nil {
			c.t.Errorf("%s, %s: %v", rt.pattern, what, err)
			return
		}
		c.cache[key] = resolved
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		c.t.Errorf("%s, %s: %v em %q", rt.pattern, what, err, body)
		return
	}
	if err := resolved.Validate(v); err != nil {
		c.t.Errorf("%s: %s fora da especificação: %v\n%s", rt.pattern, what, err, body)
	}
}
