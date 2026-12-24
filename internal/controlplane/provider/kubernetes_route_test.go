package provider

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakePods são os pods da plataforma e os rótulos deles.
type fakePods struct {
	mu     sync.Mutex
	labels map[string]map[string]string
	phase  map[string]string
	gone   map[string]bool // some entre a lista e a mudança
	fail   string
	calls  []string
}

func (f *fakePods) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/ra-control/")
	f.calls = append(f.calls, call)
	if f.fail != "" && strings.HasPrefix(call, f.fail) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"recusado"}`))
		return
	}
	if r.Method == http.MethodGet && r.URL.Query().Get("labelSelector") == "app=controlplane" {
		items := []any{}
		for _, name := range slices.Sorted(maps.Keys(f.labels)) {
			items = append(items, map[string]any{"metadata": map[string]any{"name": name, "labels": f.labels[name]}, "status": map[string]any{"phase": f.phase[name]}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		return
	}
	if r.Method == http.MethodGet {
		if r.URL.Query().Get("labelSelector") != "app=controlplane,remote-agents.active" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		items := []any{}
		for _, name := range slices.Sorted(maps.Keys(f.labels)) {
			if _, ok := f.labels[name][activeLabel]; ok {
				items = append(items, map[string]any{"metadata": map[string]any{"name": name}})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		return
	}
	name := strings.TrimPrefix(call, "PATCH pods/")
	labels, ok := f.labels[name]
	if !ok || f.gone[name] {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var body struct {
		Metadata struct{ Labels map[string]*string }
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	for key, value := range body.Metadata.Labels {
		if value == nil {
			delete(labels, key)
		} else {
			labels[key] = *value
		}
	}
	_, _ = w.Write([]byte("{}"))
}

func newRoute(t *testing.T, f *fakePods) *ActiveRoute {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return NewKubernetes(KubernetesConfig{URL: srv.URL, Namespace: "ra-exec"}, srv.Client()).ActiveRoute("ra-control", "controlplane")
}

func TestTrafegoVaiSoParaAAtiva(t *testing.T) {
	f := &fakePods{labels: map[string]map[string]string{"cp-a": {activeLabel: "true"}, "cp-b": {}, "cp-c": {activeLabel: "true"}}, gone: map[string]bool{"cp-c": true}}
	route := newRoute(t, f)
	if err := route.To(t.Context(), "cp-b"); err != nil {
		t.Fatal(err)
	}
	if f.labels["cp-a"][activeLabel] != "" || f.labels["cp-b"][activeLabel] != "true" {
		t.Errorf("%v", f.labels)
	}
	// Tirar a antiga vem antes: por um instante ninguém recebe, e nunca as duas.
	if want := []string{"GET pods", "PATCH pods/cp-a", "PATCH pods/cp-c", "PATCH pods/cp-b"}; !slices.Equal(f.calls, want) {
		t.Errorf("%v", f.calls)
	}
	f.calls = nil
	delete(f.labels, "cp-c")
	if err := route.To(t.Context(), "cp-b"); err != nil || !slices.Equal(f.calls, []string{"GET pods"}) {
		t.Errorf("repetir não muda nada: %v %v", f.calls, err)
	}
	if err := route.Leave(t.Context(), "cp-b"); err != nil || f.labels["cp-b"][activeLabel] != "" {
		t.Errorf("%v %v", f.labels, err)
	}
	if err := route.Leave(t.Context(), "nenhum"); err != nil {
		t.Errorf("um pod que já saiu não é erro: %v", err)
	}
}

func TestTrafegoQueNaoDeuParaMudar(t *testing.T) {
	for _, fail := range []string{"GET", "PATCH pods/cp-a", "PATCH pods/cp-b"} {
		f := &fakePods{labels: map[string]map[string]string{"cp-a": {activeLabel: "true"}, "cp-b": {}}, fail: fail}
		err := newRoute(t, f).To(t.Context(), "cp-b")
		if err == nil || errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", fail, err)
		}
		if fail == "PATCH pods/cp-a" && f.labels["cp-b"][activeLabel] != "" {
			t.Error("as duas receberiam o tráfego")
		}
	}
}

// A guarda da vez fica no transporte padrão, e o cliente do cluster precisa passar por ela:
// uma réplica que perdeu a vez não cria nem apaga sandbox.
func TestClienteDoClusterConectaPeloTransportePadrao(t *testing.T) {
	base := http.DefaultTransport.(*http.Transport)
	before, refused := base.DialContext, errors.New("fora da vez")
	base.DialContext = func(context.Context, string, string) (net.Conn, error) { return nil, refused }
	defer func() { base.DialContext = before }()
	if _, err := clusterTransport(nil).DialContext(t.Context(), "tcp", "kubernetes.default.svc:443"); !errors.Is(err, refused) {
		t.Errorf("conectou por fora da guarda: %v", err)
	}
}

func TestPodsQueAindaPodemTrabalhar(t *testing.T) {
	f := &fakePods{
		labels: map[string]map[string]string{"a": {awareLabel: "true"}, "b": {}, "c": {}, "d": {}},
		phase:  map[string]string{"a": "Running", "b": "Pending", "c": "Failed", "d": "Succeeded"},
	}
	got, err := newRoute(t, f).Pods(t.Context())
	if want := []PlatformPod{{"a", true}, {"b", false}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%v %v", got, err)
	}
	f.fail = "GET"
	if _, err := newRoute(t, f).Pods(t.Context()); err == nil {
		t.Error("sem resposta, parecia não haver nenhum")
	}
}
