package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// instanceCalls faz um control plane da instância criar de tudo e devolve os
// rótulos do que criou, por chamada, e os parâmetros do build e da limpeza.
func instanceCalls(t *testing.T, instance string) (labels map[string]map[string]any, build, prune url.Values) {
	t.Helper()
	fake := newFakeDocker()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/build":
			build = r.URL.Query()
			_, _ = io.WriteString(w, `{"aux":{"ID":"`+digestA+`"}}`)
			return
		case "/images/prune":
			prune = r.URL.Query()
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	d := NewDockerHTTP(ts.URL, ts.Client())
	d.Instance = instance
	ctx := context.Background()

	labels = map[string]map[string]any{}
	created := func(name, call string) {
		labels[name], _ = fake.bodies[call]["Labels"].(map[string]any)
	}
	if _, err := d.Create(ctx, spec()); err != nil {
		t.Fatal(err)
	}
	created("sandbox", "POST /containers/create")
	created("volume de login", "POST /volumes/create")
	if err := d.CopyVolume(ctx, "img:dev", "de", "para"); err != nil {
		t.Fatal(err)
	}
	created("cópia de volume", "POST /volumes/create")
	created("ajudante", "POST /containers/create")
	if err := d.SnapshotVolume(ctx, "img:dev", "de", "modelo"); err != nil {
		t.Fatal(err)
	}
	created("modelo de blueprint", "POST /volumes/create")
	if _, err := d.BuildImage(ctx, BuildRequest{Tag: "agente:1", Dockerfile: "FROM base", Volume: true}, io.Discard); err != nil {
		t.Fatal(err)
	}
	var image map[string]any
	if err := json.Unmarshal([]byte(build.Get("labels")), &image); err != nil {
		t.Fatal(err)
	}
	labels["imagem"] = image
	return labels, build, prune
}

func installStageArg(t *testing.T, build url.Values) string {
	t.Helper()
	var args map[string]string
	if err := json.Unmarshal([]byte(build.Get("buildargs")), &args); err != nil {
		t.Fatal(err)
	}
	return args[InstallStageArg]
}

func TestInstanciaMarcaTudoOQueCriaESoLimpaODela(t *testing.T) {
	labels, build, prune := instanceCalls(t, "e2e-1")
	for what, l := range labels {
		if l["remote-agents.instance"] != "e2e-1" {
			t.Errorf("%s sem o rótulo da instância: %v", what, l)
		}
	}
	if labels["sandbox"]["remote-agents.sandbox"] != "sbx-abc" || labels["ajudante"]["remote-agents.helper"] != "true" {
		t.Errorf("os rótulos próprios continuam: %v", labels)
	}
	if arg := installStageArg(t, build); arg != "e2e-1" {
		t.Errorf("a etapa intermediária leva a instância: %q", arg)
	}
	if f := prune.Get("filters"); !strings.Contains(f, `"label":["remote-agents.install-stage=e2e-1"]`) || !strings.Contains(f, `"dangling":["true"]`) {
		t.Errorf("a limpeza alcança outra instância: %s", f)
	}
}

func TestSemInstanciaNadaMudaNosRecursos(t *testing.T) {
	labels, build, prune := instanceCalls(t, "")
	for what, l := range labels {
		if _, ok := l["remote-agents.instance"]; ok {
			t.Errorf("%s ganhou rótulo de instância: %v", what, l)
		}
	}
	if arg := installStageArg(t, build); arg != InstallStageDefault {
		t.Errorf("etapa intermediária: %q", arg)
	}
	// Com o valor, a instalação única não apaga as etapas de quem tem instância.
	if f := prune.Get("filters"); !strings.Contains(f, `"label":["remote-agents.install-stage=true"]`) {
		t.Errorf("limpeza: %s", f)
	}
}
