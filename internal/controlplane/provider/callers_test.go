package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDockerDizDeQuemECadaEndereco(t *testing.T) {
	filters := ""
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		filters = r.URL.Query().Get("filters")
		on := func(ip string) map[string]any {
			return map[string]any{"Networks": map[string]any{"net": map[string]string{"IPAddress": ip}, "outra": map[string]string{"IPAddress": "10.9.9.9"}}}
		}
		label := func(id, instance string) map[string]string {
			return map[string]string{"remote-agents.sandbox": id, "remote-agents.instance": instance}
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"Names": []string{"/ra-sbx-a"}, "Labels": label("sbx-a", "acme"), "NetworkSettings": on("172.20.0.4")},
			{"Names": []string{"/quirky_euler"}, "Labels": map[string]string{"maintainer": "x"}, "NetworkSettings": on("172.20.0.5")},
			{"Names": []string{"/quirky_curie"}, "Labels": label("sbx-a", "acme"), "NetworkSettings": on("172.20.0.6")},
			{"Names": []string{"/ra-sbx-b"}, "Labels": label("sbx-b", "outra"), "NetworkSettings": on("172.20.0.7")},
			{"Names": []string{"/ra-sbx-c"}, "Labels": label("sbx-c", "acme"), "NetworkSettings": on("")},
			{"Names": []string{"/ra-wed-1"}, "Labels": map[string]string{"remote-agents.web-editor": "wed-1", "remote-agents.web-editor-of": "sbx-a", "remote-agents.instance": "acme"}, "NetworkSettings": on("172.20.0.8")},
		})
	}))
	defer ts.Close()
	d := NewDockerHTTP(ts.URL, ts.Client())
	d.Instance = "acme"
	got, err := d.Endpoints(context.Background(), "net")
	if err != nil {
		t.Fatal(err)
	}
	want := []Endpoint{
		{IPs: []string{"172.20.0.4"}, Sandbox: "sbx-a"},
		{IPs: []string{"172.20.0.5"}, Build: true},
		{IPs: []string{"172.20.0.6"}},                   // um Dockerfile com o rótulo de uma sandbox não vira ela
		{IPs: []string{"172.20.0.7"}},                   // de outra instalação
		{Sandbox: "sbx-c"},                              // ainda sem endereço
		{IPs: []string{"172.20.0.8"}, Sandbox: "sbx-a"}, // o editor no navegador usa a rede da sandbox dele
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("veio %+v", got)
	}
	if filters != `{"network":["net"],"status":["running"]}` {
		t.Fatalf("só os ligados, só os da rede: %s", filters)
	}
	ts.Close()
	if _, err := d.Endpoints(context.Background(), "net"); err == nil {
		t.Fatal("Docker fora do ar deveria falhar")
	}
}

func TestKubernetesDizDeQuemECadaEndereco(t *testing.T) {
	k, fake := setupKube(t)
	pod := func(name, label, value, phase, ip string, meta map[string]any) {
		m := map[string]any{"labels": map[string]string{label: value}}
		for key, v := range meta {
			m[key] = v
		}
		fake.objects["pods/"+name] = map[string]any{"metadata": m, "status": map[string]any{"phase": phase, "podIP": ip, "podIPs": []any{map[string]any{"ip": ip}, map[string]any{"ip": "fd00::" + ip[len(ip)-1:]}}}}
	}
	pod("a", "remote-agents.sandbox", "sbx-a", "Running", "10.42.0.4", nil)
	pod("b", "remote-agents.build", "true", "Running", "10.42.0.5", nil)
	pod("c", "remote-agents.sandbox", "sbx-c", "Succeeded", "10.42.0.4", nil)
	pod("d", "remote-agents.sandbox", "sbx-d", "Running", "10.42.0.6", map[string]any{"deletionTimestamp": "2026-12-23T10:00:00Z"})
	pod("e", "app", "outro", "Running", "10.42.0.7", nil)
	got, err := k.Endpoints(context.Background(), "ignorada")
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(got, func(a, b Endpoint) int { return strings.Compare(a.IPs[0], b.IPs[0]) })
	want := []Endpoint{
		{IPs: []string{"10.42.0.4", "fd00::4"}, Sandbox: "sbx-a"},
		{IPs: []string{"10.42.0.5", "fd00::5"}, Build: true},
		{IPs: []string{"10.42.0.6", "fd00::6"}, Sandbox: "sbx-d", Stopping: true},
		{IPs: []string{"10.42.0.7", "fd00::7"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("veio %+v", got)
	}
	fake.failCall = "GET pods"
	if _, err := k.Endpoints(context.Background(), ""); err == nil {
		t.Fatal("sem permissão para listar deveria falhar")
	}
}
