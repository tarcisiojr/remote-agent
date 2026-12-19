package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeDocker imita as rotas da API do Docker Engine usadas pelo provider.
type fakeDocker struct {
	mu        sync.Mutex
	calls     []string
	bodies    map[string]map[string]any
	running   map[string]bool
	failPath  string
	exitCode  int
	nextID    int
	missingID string
}

func newFakeDocker() *fakeDocker {
	return &fakeDocker{bodies: map[string]map[string]any{}, running: map[string]bool{}}
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := r.Method + " " + r.URL.Path
	f.calls = append(f.calls, call)
	if r.Body != nil {
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		if json.Unmarshal(data, &body) == nil {
			f.bodies[call] = body
		}
	}
	if f.failPath != "" && strings.HasPrefix(call, f.failPath) {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "falha simulada"})
		return
	}
	switch {
	case f.missingID != "" && strings.Contains(r.URL.Path, f.missingID):
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"no such container"}`))
	case call == "POST /volumes/create":
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	case call == "POST /containers/create":
		f.nextID++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": "c" + string(rune('0'+f.nextID))})
	case strings.HasSuffix(r.URL.Path, "/start"):
		id := strings.Split(r.URL.Path, "/")[2]
		if f.running[id] {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		f.running[id] = true
		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(r.URL.Path, "/stop"):
		f.running[strings.Split(r.URL.Path, "/")[2]] = false
		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(r.URL.Path, "/wait"):
		_ = json.NewEncoder(w).Encode(map[string]int{"StatusCode": f.exitCode})
	case strings.HasSuffix(r.URL.Path, "/json"):
		id := strings.Split(r.URL.Path, "/")[2]
		_ = json.NewEncoder(w).Encode(map[string]any{"State": map[string]bool{"Running": f.running[id]}})
	case r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusTeapot)
	}
}

func (f *fakeDocker) has(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == call {
			return true
		}
	}
	return false
}

func setup(t *testing.T) (*Docker, *fakeDocker) {
	t.Helper()
	fake := newFakeDocker()
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)
	return NewDockerHTTP(ts.URL+"/", ts.Client()), fake
}

func spec() Spec {
	return Spec{
		SandboxID: "sbx-abc", OwnerID: "u1", Image: "img:dev", MemoryMB: 1024, Network: "net",
		Env:             map[string]string{"B": "2", "A": "1"},
		WorkspaceVolume: "ra-ws-sbx-abc", WorkspaceMount: "/home/dev/workspace",
		HomeVolume: "ra-home-u1", HomeMount: "/home/dev/.agent-home",
	}
}

func TestCreateMontaContainerSeguroEIniciado(t *testing.T) {
	d, fake := setup(t)
	ref, err := d.Create(context.Background(), spec())
	if err != nil || ref != "c1" {
		t.Fatalf("Create = %q, %v", ref, err)
	}
	body := fake.bodies["POST /containers/create"]
	if body["Image"] != "img:dev" || body["Hostname"] != "sbx-abc" {
		t.Fatalf("corpo: %v", body)
	}
	env := body["Env"].([]any)
	if env[0] != "A=1" || env[1] != "B=2" {
		t.Fatalf("env deveria vir ordenado: %v", env)
	}
	hc := body["HostConfig"].(map[string]any)
	if hc["NetworkMode"] != "net" || hc["Memory"].(float64) != 1024<<20 || hc["Init"] != true {
		t.Fatalf("host config: %v", hc)
	}
	if caps := hc["CapDrop"].([]any); caps[0] != "ALL" {
		t.Fatalf("deveria remover todas as capabilities: %v", caps)
	}
	binds := hc["Binds"].([]any)
	if binds[0] != "ra-ws-sbx-abc:/home/dev/workspace" || binds[1] != "ra-home-u1:/home/dev/.agent-home" {
		t.Fatalf("binds: %v", binds)
	}
	if !fake.has("POST /containers/c1/start") {
		t.Fatal("container deveria ser iniciado")
	}
	running, err := d.Running(context.Background(), ref)
	if err != nil || !running {
		t.Fatalf("Running = %v, %v", running, err)
	}
}

func TestCreateComTemplateCopiaOWorkspace(t *testing.T) {
	d, fake := setup(t)
	s := spec()
	s.TemplateVolume = "ra-tpl-api"
	if _, err := d.Create(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if !fake.has("POST /containers/c1/wait") || !fake.has("DELETE /containers/c1") {
		t.Fatalf("a cópia deveria rodar e remover o container auxiliar: %v", fake.calls)
	}
}

func TestCopyVolumeFalha(t *testing.T) {
	d, fake := setup(t)
	fake.exitCode = 1
	if err := d.CopyVolume(context.Background(), "img", "a", "b"); err == nil || !strings.Contains(err.Error(), "código 1") {
		t.Fatalf("esperava erro de saída: %v", err)
	}
}

func TestCicloStartStopDelete(t *testing.T) {
	d, fake := setup(t)
	ctx := context.Background()
	ref, _ := d.Create(ctx, spec())
	if err := d.Start(ctx, ref); err != nil { // já rodando: 304 conta como sucesso
		t.Fatal(err)
	}
	if err := d.Stop(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if running, _ := d.Running(ctx, ref); running {
		t.Fatal("deveria estar parado")
	}
	if err := d.Delete(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteVolume(ctx, "ra-ws-sbx-abc"); err != nil {
		t.Fatal(err)
	}
	if !fake.has("DELETE /volumes/ra-ws-sbx-abc") {
		t.Fatal("volume deveria ser removido")
	}
}

func TestErrosDaAPI(t *testing.T) {
	d, fake := setup(t)
	ctx := context.Background()
	fake.missingID = "sumiu"
	if _, err := d.Running(ctx, "sumiu"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404 deveria virar ErrNotFound: %v", err)
	}
	fake.failPath = "POST /containers/create"
	if _, err := d.Create(ctx, spec()); err == nil || !strings.Contains(err.Error(), "falha simulada") {
		t.Fatalf("erro da API deveria trazer a mensagem: %v", err)
	}
	fake.failPath = "POST /volumes/create"
	if _, err := d.Create(ctx, spec()); err == nil {
		t.Fatal("falha ao criar volume deveria propagar")
	}
	fake.failPath = "POST /containers/c"
	fake.nextID = 0
	fake.failPath = ""
}

func TestDockerForaDoAr(t *testing.T) {
	d := NewDockerSocket("/tmp/nao-existe.sock")
	if _, err := d.Running(context.Background(), "x"); err == nil {
		t.Fatal("esperava erro de conexão")
	}
}
