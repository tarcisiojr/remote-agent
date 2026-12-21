package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func setupBuilder(t *testing.T) (*Kubernetes, *fakeKube) {
	t.Helper()
	k, fake := setupKube(t)
	k.cfg.DockerImage, k.cfg.Registry, k.cfg.RegistryIP = "dockerd:1", "10.43.250.250:5000", "10.43.250.250"
	return k, fake
}

var buildReq = BuildRequest{Tag: "10.43.250.250:5000/remote-agents/blueprint-a:1", Dockerfile: "FROM base\nRUN make\n", Proxy: "http://egress:3128", NoProxy: "egress", GoProxy: "http://egress:3128/go", MemoryMB: 4096}

// buildPodOf devolve o pod de build criado, que o provider já apagou ao terminar.
func buildPodOf(t *testing.T, k *Kubernetes) map[string]any {
	t.Helper()
	return buildPodFor(t, k, buildReq)
}

func buildPodFor(t *testing.T, k *Kubernetes, req BuildRequest) map[string]any {
	t.Helper()
	var pod map[string]any
	data, _ := json.Marshal(k.buildPod("ra-build-x", req, []object{{"ip": "10.43.0.7", "hostnames": []string{"egress"}}}))
	if err := json.Unmarshal(data, &pod); err != nil {
		t.Fatal(err)
	}
	return pod
}

func TestKubernetesConstroiAImagemNumPodDescartavel(t *testing.T) {
	k, fake := setupBuilder(t)
	if !k.CanBuild() || k.ImageName("remote-agents/blueprint-a:1") != buildReq.Tag {
		t.Fatalf("CanBuild/ImageName: %v %s", k.CanBuild(), k.ImageName("x"))
	}
	var log strings.Builder
	if err := k.BuildImage(context.Background(), buildReq, &log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "Step 2/2 : RUN make") {
		t.Fatalf("log: %q", log.String())
	}
	created := slices.IndexFunc(fake.calls, func(c string) bool { return c == "POST pods" })
	deleted := slices.IndexFunc(fake.calls, func(c string) bool { return strings.HasPrefix(c, "DELETE pods/ra-build-") })
	if created < 0 || deleted < created {
		t.Fatalf("o pod de build precisa ser criado e apagado: %v", fake.calls)
	}

	spec := buildPodOf(t, k)["spec"].(map[string]any)
	if spec["runtimeClassName"] != "kata" || spec["restartPolicy"] != "Never" || spec["dnsPolicy"] != "None" {
		t.Fatalf("spec: %v", spec)
	}
	containers := spec["containers"].([]any)
	build, dockerd := containers[0].(map[string]any), containers[1].(map[string]any)
	if build["securityContext"].(map[string]any)["allowPrivilegeEscalation"] != false || dockerd["name"] != "dockerd" {
		t.Fatalf("só o dockerd pode ser privilegiado: %v", containers)
	}
	env := map[string]string{}
	for _, e := range build["env"].([]any) {
		e := e.(map[string]any)
		env[e["name"].(string)] = e["value"].(string)
	}
	if !strings.Contains(env["ADD_HOSTS"], "--add-host=egress:10.43.0.7") || !strings.Contains(env["ADD_HOSTS"], "--add-host=10.43.250.250:10.43.250.250") ||
		env["NO_PROXY"] != "egress,10.43.250.250" || env["MEMORY"] != "4096m" || env["TAG"] != buildReq.Tag {
		t.Fatalf("ambiente do build: %v", env)
	}
	if !strings.Contains(dockerdEnv(dockerd), "INSECURE_REGISTRY=10.43.250.250:5000") {
		t.Fatalf("o dockerd precisa aceitar o registry sem TLS: %v", dockerd["env"])
	}
	if env["CHECK"] == "" {
		t.Fatal("a imagem de blueprint é conferida")
	}
	if env["NO_CACHE"] != "" {
		t.Fatalf("o build de blueprint aproveita o cache: %q", env["NO_CACHE"])
	}
	agent := buildReq
	agent.Volume, agent.NoCache = true, true
	builder := buildPodFor(t, k, agent)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	if strings.Contains(dockerdEnv(builder), "CHECK=test") || !strings.Contains(dockerdEnv(builder), "CHECK= ") {
		t.Fatalf("a imagem de um agente não roda para ser conferida: %v", builder["env"])
	}
	if !strings.Contains(dockerdEnv(builder), "NO_CACHE=--no-cache") || !strings.Contains(buildScript, "$ADD_HOSTS $NO_CACHE") {
		t.Fatalf("a instalação de um agente roda sem cache: %v", builder["env"])
	}
}

func dockerdEnv(c map[string]any) string {
	var out []string
	for _, e := range c["env"].([]any) {
		e := e.(map[string]any)
		out = append(out, e["name"].(string)+"="+e["value"].(string))
	}
	return strings.Join(out, " ")
}

func TestKubernetesBuildExplicaAsFalhas(t *testing.T) {
	for code, want := range map[int]string{42: "partir da imagem base", 43: "recusou a imagem", 2: "código 2"} {
		k, fake := setupBuilder(t)
		fake.exitCode = code
		if err := k.BuildImage(context.Background(), buildReq, &strings.Builder{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("código %d: %v", code, err)
		}
	}
	k, fake := setupBuilder(t)
	fake.waiting = "ErrImagePull"
	if err := k.BuildImage(context.Background(), buildReq, &strings.Builder{}); err == nil || !strings.Contains(err.Error(), "não iniciou") {
		t.Fatalf("imagem que não baixa: %v", err)
	}
	fake.waiting, fake.failCall = "", "POST pods"
	if err := k.BuildImage(context.Background(), buildReq, &strings.Builder{}); err == nil {
		t.Fatal("criar o pod falhou")
	}
	k.cfg.Registry = ""
	if k.CanBuild() || k.BuildImage(context.Background(), buildReq, &strings.Builder{}) != ErrDockerUnavailable {
		t.Fatal("sem registry não constrói")
	}
	if registryPort("reg") != "" || registryHost("reg:5000") != "reg" {
		t.Fatal("registryPort/registryHost")
	}
}

func TestKubernetesApagaAImagemDoRegistry(t *testing.T) {
	var calls []string
	missing := false
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch {
		case missing:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodHead && !strings.Contains(r.Header.Get("Accept"), "application/vnd.oci.image.index.v1+json"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodHead:
			w.Header().Set("Docker-Content-Digest", "sha256:abc")
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(reg.Close)
	u, _ := url.Parse(reg.URL)
	k, fake := setupBuilder(t)
	k.cfg.Registry, k.cfg.RegistryIP = "reg.local:"+u.Port(), u.Hostname()
	ctx := context.Background()
	// Uma sandbox suspensa ainda monta a imagem do agente: ela fica.
	agent := k.ImageName("remote-agents/agent-acme:1")
	suspended := kubeSpec
	suspended.Agents = []AgentImage{{ID: "acme", Image: agent}}
	if _, err := k.Create(ctx, suspended); err != nil {
		t.Fatal(err)
	}
	if err := k.RemoveImage(ctx, agent); !errors.Is(err, ErrInUse) || len(calls) != 0 {
		t.Fatalf("imagem em uso: %v %v", err, calls)
	}
	fake.failCall = "GET statefulsets"
	if err := k.RemoveImage(ctx, agent); err == nil || len(calls) != 0 {
		t.Fatalf("sem saber se está em uso, não apaga: %v", err)
	}
	fake.failCall = ""
	if err := k.RemoveImage(ctx, k.ImageName("remote-agents/blueprint-a:1")); err != nil {
		t.Fatal(err)
	}
	want := []string{"HEAD /v2/remote-agents/blueprint-a/manifests/1", "DELETE /v2/remote-agents/blueprint-a/manifests/sha256:abc"}
	if !slices.Equal(calls, want) {
		t.Fatalf("chamadas: %v", calls)
	}
	missing = true
	if err := k.RemoveImage(ctx, k.ImageName("remote-agents/blueprint-a:1")); err != nil {
		t.Fatalf("já apagada: %v", err)
	}
	if err := k.RemoveImage(ctx, "remote-agents/sandbox:1"); err != nil {
		t.Fatalf("fora do registry: %v", err)
	}
	reg.Close()
	if err := k.RemoveImage(ctx, k.ImageName("remote-agents/blueprint-a:1")); err == nil {
		t.Fatal("registry fora do ar")
	}
}
