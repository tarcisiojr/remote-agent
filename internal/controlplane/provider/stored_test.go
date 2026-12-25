package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRegistry é um registry com estes manifestos, por "repositório:tag" ou
// "repositório@digest", que devolve as listas em páginas de dois.
type fakeRegistry struct {
	mu        sync.Mutex
	manifests map[string]string // → corpo; o digest é digestOfText
	blobs     map[string]bool
	calls     []string
	fail      string // começo do caminho que responde 500
	down      bool
	leaving   int // pedidos que ainda atende depois de parado
}

func digestOfText(s string) string { return "sha256:" + fmt.Sprintf("%064x", len(s)) }

func (r *fakeRegistry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	path := req.URL.Path
	r.calls = append(r.calls, req.Method+" "+path)
	if r.down && r.leaving > 0 {
		r.leaving--
	} else if r.down || r.fail != "" && strings.HasPrefix(path, r.fail) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	page := func(key string, all []string) {
		slices.Sort(all)
		all = slices.Compact(all)
		if i := slices.Index(all, req.URL.Query().Get("last")); i >= 0 {
			all = all[i+1:]
		}
		if len(all) > 2 {
			all = all[:2]
			w.Header().Set("Link", "<"+path+"?last="+all[1]+"&n=2>; rel=\"next\"")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{key: all})
	}
	switch {
	case path == "/v2/":
	case path == "/v2/_catalog":
		var repos []string
		for name := range r.manifests {
			repos = append(repos, name[:strings.LastIndexAny(name, ":@")])
		}
		repos = append(repos, "remote-agents/vazio")
		for i, name := range repos { // "repo@sha256" do corte de um digest
			repos[i] = strings.TrimSuffix(name, "@sha256")
		}
		page("repositories", repos)
	case strings.HasSuffix(path, "/tags/list"):
		repo := strings.TrimSuffix(strings.TrimPrefix(path, "/v2/"), "/tags/list")
		var tags []string
		for name := range r.manifests {
			if tag, ok := strings.CutPrefix(name, repo+":"); ok {
				tags = append(tags, tag)
			}
		}
		if len(tags) == 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		page("tags", tags)
	case strings.Contains(path, "/blobs/"):
		if !r.blobs[path[strings.LastIndex(path, "/")+1:]] {
			w.WriteHeader(http.StatusNotFound)
		}
	default:
		repo, ref, _ := strings.Cut(strings.TrimPrefix(path, "/v2/"), "/manifests/")
		body, ok := r.manifests[repo+":"+ref]
		if !ok {
			body, ok = r.manifests[repo+"@"+ref]
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Docker-Content-Digest", digestOfText(body))
		_, _ = io.WriteString(w, body)
	}
}

func onFakeRegistry(t *testing.T) (*Kubernetes, *fakeKube, *fakeRegistry) {
	t.Helper()
	r := &fakeRegistry{manifests: map[string]string{}, blobs: map[string]bool{}}
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	u, _ := url.Parse(ts.URL)
	k, fake := setupBuilder(t)
	k.cfg.Registry, k.cfg.RegistryIP = "reg.local:"+u.Port(), u.Hostname()
	return k, fake, r
}

func TestKubernetesListaAsImagensDoRegistry(t *testing.T) {
	k, fake, r := onFakeRegistry(t)
	ctx := t.Context()
	image := func(config string) string {
		return `{"config":{"digest":"sha256:` + config + `","size":1},"layers":[{"digest":"sha256:base","size":100},{"digest":"sha256:l-` + config + `","size":7}]}`
	}
	arm := image("arm64-aaaa")
	r.manifests["remote-agents/blueprint-a:1"] = image("a")
	r.manifests["remote-agents/blueprint-a:2"] = image("bb")
	r.manifests["remote-agents/blueprint-a:3"] = image("a")
	r.manifests["acme/loja:1"] = `{"manifests":[{"digest":"` + digestOfText(arm) + `","size":3},{"digest":"` + digestB + `","size":3},{"digest":"estranho"}]}`
	r.manifests["acme/loja@"+digestOfText(arm)] = arm
	suspended := kubeSpec
	suspended.Image = k.ImageName("remote-agents/blueprint-a:1") // de antes dos digests
	if _, err := k.Create(ctx, suspended); err != nil {
		t.Fatal(err)
	}
	got, err := k.ListImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]StoredImage{}
	for _, i := range got {
		seen[strings.TrimPrefix(i.Name, k.cfg.Registry+"/")] = i
	}
	a := seen["remote-agents/blueprint-a:1"]
	if len(got) != 4 || a.Digest != digestOfText(image("a")) || a.Layers["sha256:base"] != 100 || a.Layers["sha256:l-a"] != 7 || a.Layers["sha256:a"] != 1 {
		t.Fatalf("lista: %+v", got)
	}
	if !a.InUse || !seen["remote-agents/blueprint-a:3"].InUse || seen["remote-agents/blueprint-a:2"].InUse {
		t.Fatalf("a suspensa segura a imagem e o outro nome do mesmo conteúdo: %+v", got)
	}
	if shop := seen["acme/loja:1"]; shop.Layers["sha256:l-arm64-aaaa"] != 7 {
		t.Fatalf("as partes de cada arquitetura contam: %+v", shop)
	}
	// Apagar o outro nome levaria o conteúdo da suspensa.
	if err := k.RemoveImage(ctx, k.ImageName("remote-agents/blueprint-a:3")); !errors.Is(err, ErrInUse) {
		t.Fatalf("o mesmo conteúdo com outro nome: %v", err)
	}
	for _, path := range []string{"/v2/_catalog", "/v2/acme/loja/tags", "/v2/acme/loja/manifests/1", "/v2/acme/loja/manifests/sha256", "/v2/remote-agents/blueprint-a/manifests/1"} {
		r.fail = path
		if _, err := k.ListImages(ctx); err == nil {
			t.Errorf("%s: uma lista pela metade esconderia o que está em uso", path)
		}
	}
	if err := k.RemoveImage(ctx, k.ImageName("remote-agents/blueprint-a:3")); err == nil || errors.Is(err, ErrInUse) {
		t.Fatalf("sem ler o conteúdo da suspensa, não apaga: %v", err)
	}
	r.fail = ""
	fake.failCall = "GET statefulsets"
	if _, err := k.ListImages(ctx); err == nil {
		t.Error("sem saber o que as sandboxes usam")
	}
	k.cfg.Registry = ""
	if _, err := k.ListImages(ctx); !errors.Is(err, ErrDockerUnavailable) || k.OnRegistry() {
		t.Errorf("sem registry: %v", err)
	}
}

func TestRespostasEstranhasDoRegistry(t *testing.T) {
	k, _, _ := onFakeRegistry(t)
	body, digest, link := `{"tags":["1"],"repositories":["a"]}`, "", ""
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Docker-Content-Digest", digest)
		w.Header().Set("Link", link)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(ts.Close)
	u, _ := url.Parse(ts.URL)
	k.cfg.Registry, k.cfg.RegistryIP = "reg.local:"+u.Port(), u.Hostname()
	if _, err := k.ListImages(t.Context()); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Errorf("sem digest: %v", err)
	}
	link = `<http://outro.example.com/v2/_catalog>; rel="next"`
	if names, err := k.registryNames(t.Context(), "/v2/_catalog"); err != nil || len(names) != 2 {
		t.Errorf("a página seguinte é sempre do mesmo registry: %v %v", names, err)
	}
	body = "<html>"
	if _, err := k.ListImages(t.Context()); err == nil {
		t.Error("resposta que não é JSON")
	}
	ts.Close()
	if _, err := k.ListImages(t.Context()); err == nil {
		t.Error("registry fora do ar")
	}
	if _, err := k.HasLayer(t.Context(), k.ImageName("a:1"), digestA); err == nil {
		t.Error("conferir com o registry fora do ar")
	}
}

func TestDockerListaSoAsDaInstancia(t *testing.T) {
	fail := ""
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if r.URL.Path == "/containers/json" {
			if r.URL.Query().Get("all") != "1" {
				t.Error("os containers parados também contam")
			}
			_, _ = io.WriteString(w, `[{"Image":"x","ImageID":"sha256:usada","Mounts":[{"Type":"image","Name":"sha256:agente"},{"Type":"volume","Name":"sha256:livre"}]}]`)
			return
		}
		if !strings.Contains(r.URL.Query().Get("filters"), "remote-agents.blueprint=true") {
			t.Errorf("filtro: %s", r.URL)
		}
		_, _ = io.WriteString(w, `[
			{"Id":"sha256:livre","RepoTags":["remote-agents/blueprint-a:1","remote-agents/blueprint-a:2"],"Labels":{"remote-agents.instance":"e2e"},"Size":100,"SharedSize":60},
			{"Id":"sha256:usada","RepoTags":["remote-agents/blueprint-b:1"],"Labels":{"remote-agents.instance":"e2e"},"Size":100,"SharedSize":-1},
			{"Id":"sha256:agente","RepoTags":["remote-agents/agent-c:1"],"Labels":{"remote-agents.instance":"e2e"},"Size":100,"SharedSize":0},
			{"Id":"sha256:sem-nome","RepoTags":[],"Labels":{"remote-agents.instance":"e2e"},"Size":100},
			{"Id":"sha256:outra","RepoTags":["remote-agents/blueprint-d:1"],"Labels":{"remote-agents.instance":"outra"},"Size":100},
			{"Id":"sha256:unica","RepoTags":["remote-agents/blueprint-e:1"],"Labels":{"remote-agents.blueprint":"true"},"Size":100}]`)
	}))
	t.Cleanup(ts.Close)
	d := NewDockerHTTP(ts.URL, ts.Client())
	names := func() (out []string) {
		t.Helper()
		list, err := d.ListImages(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range list {
			out = append(out, fmt.Sprintf("%s %d %v", strings.TrimPrefix(i.Name, "remote-agents/"), i.Layers[i.Digest], i.InUse))
		}
		return out
	}
	d.Instance = "e2e"
	if got := names(); !slices.Equal(got, []string{"blueprint-a:1 40 false", "blueprint-a:2 40 false", "blueprint-b:1 100 true", "agent-c:1 100 true"}) {
		t.Fatalf("da instância: %q", got)
	}
	d.Instance = ""
	if got := names(); !slices.Equal(got, []string{"blueprint-e:1 100 false"}) {
		t.Fatalf("a instalação única não vê as das outras: %q", got)
	}
	for _, fail = range []string{"/containers/json", "/images/json"} {
		if _, err := d.ListImages(t.Context()); err == nil {
			t.Errorf("%s fora", fail)
		}
	}
}

// deployment é o Deployment do registry: o pod sai e entra um passo depois do pedido.
type deployment struct {
	mu              sync.Mutex
	wanted, running int
	registry        *fakeRegistry
	history         []string
	fail            string
	stuck           bool // não volta a responder
}

func (d *deployment) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.URL.Path != "/apis/apps/v1/namespaces/plataforma/deployments/registry/scale" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var body struct{ Spec struct{ Replicas int } }
	if r.Method == http.MethodPatch {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if call := fmt.Sprint(r.Method, " ", body.Spec.Replicas); d.fail != "" && strings.HasPrefix(call, d.fail) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPatch {
		d.wanted = body.Spec.Replicas
		d.history = append(d.history, fmt.Sprint(d.wanted))
	} else {
		d.running = d.wanted
	}
	d.registry.mu.Lock()
	d.registry.down = d.wanted == 0 || d.stuck
	d.registry.mu.Unlock()
	_, _ = fmt.Fprintf(w, `{"spec":{"replicas":%d},"status":{"replicas":%d}}`, d.wanted, d.running)
}

func withDeployment(t *testing.T) (*Kubernetes, *deployment) {
	t.Helper()
	k, _, r := onFakeRegistry(t)
	d := &deployment{wanted: 1, running: 1, registry: r}
	ts := httptest.NewServer(d)
	t.Cleanup(ts.Close)
	k.cfg.URL, k.cfg.RegistryNamespace, k.poll = ts.URL, "plataforma", time.Millisecond
	return k, d
}

func TestRegistryParaEVolta(t *testing.T) {
	k, d := withDeployment(t)
	ctx := t.Context()
	stopping := func() error {
		if len(d.history) != 0 {
			t.Error("quem chama precisa saber antes de o registry parar")
		}
		return nil
	}
	if err := k.CompactRegistry(ctx, stopping); err != nil || !slices.Equal(d.history, []string{"0", "1"}) {
		t.Fatalf("parar e voltar: %v %v", d.history, err)
	}
	// Com alguém usando o registry, nada acontece.
	k.registry.RLock()
	if err := k.CompactRegistry(ctx, func() error { t.Error("não devia parar"); return nil }); !errors.Is(err, ErrRegistryBusy) {
		t.Fatalf("ocupado: %v", err)
	}
	k.registry.RUnlock()
	refused := errors.New("banco fora")
	if err := k.CompactRegistry(ctx, func() error { return refused }); !errors.Is(err, refused) || len(d.history) != 2 {
		t.Fatalf("sem anotar a parada, ele não para: %v %v", err, d.history)
	}
	// Sem permissão, ele nem para, e continua respondendo.
	d.fail = "PATCH 0"
	if err := k.CompactRegistry(ctx, func() error { return nil }); err == nil || d.wanted != 1 {
		t.Fatalf("sem permissão: %v", err)
	}
	d.fail = ""
	k.cfg.RegistryNamespace = ""
	if err := k.CompactRegistry(ctx, stopping); !errors.Is(err, ErrDockerUnavailable) || k.CanCompact() {
		t.Fatalf("sem a opção do chart: %v", err)
	}
	if err := k.StartRegistry(ctx); err != nil {
		t.Fatalf("sem a permissão, só espera ele responder: %v", err)
	}
}

// O pod que está saindo some das réplicas antes de parar de responder. Religar nessa hora
// faria a resposta dele passar pela do novo, com o disco ainda por coletar.
func TestRegistryEsperaOPodAntigoCalar(t *testing.T) {
	k, d := withDeployment(t)
	d.registry.leaving = 3
	if err := k.CompactRegistry(t.Context(), func() error { return nil }); err != nil || !slices.Equal(d.history, []string{"0", "1"}) {
		t.Fatalf("parar e voltar: %v %v", err, d.history)
	}
	if d.registry.leaving > 0 {
		t.Error("religou com o pod antigo ainda respondendo")
	}
}

// O desligamento do control plane no meio não deixa o registry parado.
func TestRegistryVoltaMesmoComOPedidoCancelado(t *testing.T) {
	k, d := withDeployment(t)
	ctx, cancel := context.WithCancel(t.Context())
	if err := k.CompactRegistry(ctx, func() error { cancel(); return nil }); err == nil {
		t.Fatal("a parada não terminou")
	}
	if d.wanted != 1 || k.StartRegistry(t.Context()) != nil {
		t.Fatalf("de volta: %v", d.history)
	}
}

func TestLigarORegistryParado(t *testing.T) {
	k, d := withDeployment(t)
	d.wanted, d.running, d.registry.down = 0, 0, true
	if err := k.StartRegistry(t.Context()); err != nil || d.wanted != 1 {
		t.Fatalf("religar: %v %v", err, d.history)
	}
	if err := k.StartRegistry(t.Context()); err != nil || len(d.history) != 1 {
		t.Fatalf("já ligado, nada a pedir: %v %v", err, d.history)
	}
	d.fail = "GET"
	if err := k.StartRegistry(t.Context()); err == nil {
		t.Error("sem saber se ele está parado")
	}
	d.fail, d.stuck = "", true
	d.registry.down = true
	ctx, cancel := context.WithTimeout(t.Context(), time.Second) // sobra para os pedidos antes da espera
	defer cancel()
	if err := k.StartRegistry(ctx); err == nil || !strings.Contains(err.Error(), "o registry responder") {
		t.Errorf("não voltou: %v", err)
	}
}

func TestRegistryDizSeAindaGuardaAParte(t *testing.T) {
	k, _, r := onFakeRegistry(t)
	r.blobs[digestA] = true
	image := k.ImageName("remote-agents/blueprint-a:1")
	for layer, want := range map[string]bool{digestA: true, digestB: false} {
		if got, err := k.HasLayer(t.Context(), image, layer); err != nil || got != want {
			t.Errorf("%s: %v %v", layer, got, err)
		}
	}
	for _, c := range [][2]string{{"ghcr.io/acme/a:1", digestA}, {image, "estranho"}} {
		if _, err := k.HasLayer(t.Context(), c[0], c[1]); !errors.Is(err, ErrNotFound) {
			t.Errorf("%v: %v", c, err)
		}
	}
	r.down = true
	if _, err := k.HasLayer(t.Context(), image, digestA); err == nil {
		t.Error("um erro do registry não é uma resposta")
	}
}
