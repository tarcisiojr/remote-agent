package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func setupBuilder(t *testing.T) (*Kubernetes, *fakeKube) {
	t.Helper()
	k, fake := setupKube(t)
	k.cfg.DockerImage, k.cfg.Registry, k.cfg.RegistryIP = "dockerd:1", "10.43.250.250:5000", "10.43.250.250"
	return k, fake
}

// withRegistry põe no lugar do registry do cluster um que responde digest, e no log
// de término do build, message.
func withRegistry(t *testing.T, k *Kubernetes, fake *fakeKube, digest, message string) BuildRequest {
	t.Helper()
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if digest == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Docker-Content-Digest", digest)
	}))
	t.Cleanup(reg.Close)
	u, _ := url.Parse(reg.URL)
	k.cfg.Registry, k.cfg.RegistryIP, fake.message = "reg.local:"+u.Port(), u.Hostname(), message
	req := buildReq
	req.Tag, req.Base = k.ImageName("remote-agents/blueprint-a:1"), "ghcr.io/acme/sandbox:1"
	return req
}

func TestKubernetesConfereODigestComORegistry(t *testing.T) {
	for name, c := range map[string]struct {
		stored, message string
		want            Built
	}{
		"igual":             {digestA, digestA + "\n", Built{Digest: digestA}},
		"com a base":        {digestA, digestA + "\n" + digestB + "\n", Built{Digest: digestA, BaseDigest: digestB}},
		"outro":             {digestB, digestA, Built{}},
		"sem mensagem":      {digestA, "", Built{}},
		"mensagem estranha": {digestA, "sha256:abc", Built{}},
		"não chegou":        {"", digestA, Built{}},
	} {
		k, fake := setupBuilder(t)
		req := withRegistry(t, k, fake, c.stored, c.message)
		got, err := k.BuildImage(t.Context(), req, &strings.Builder{})
		if c.want.BaseDigest != "" {
			c.want.Base = k.baseCopy(req.Base)
		}
		if got != c.want || (err == nil) != (c.want.Digest != "") {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	k, _ := setupBuilder(t)
	if _, err := k.ResolveImage(t.Context(), "ghcr.io/acme/sandbox:1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outro registry: %v", err)
	}
	if ref := k.ImageRef("reg/a:1", digestA); ref != "reg/a:1@"+digestA || k.baseCopy("") != "" {
		t.Fatalf("referência: %s", ref)
	}
}

// O texto roda de verdade, com um docker de mentira: a porta no nome do registry e
// outro digest da mesma imagem não podem confundi-lo.
func TestScriptDoBuildDizOsDigests(t *testing.T) {
	dir := t.TempDir()
	out, tag := filepath.Join(dir, "saida"), "10.43.250.250:5000/remote-agents/blueprint-a:1-ab"
	docker := `#!/bin/sh
case "$1 $2 $3" in
"image inspect --format") echo "docker.io/outra@` + digestB + `"; echo "${5%:*}@$DIGEST" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(docker), 0o755); err != nil {
		t.Fatal(err)
	}
	script := strings.NewReplacer("/dev/termination-log", out, "/tmp/ctx", filepath.Join(dir, "ctx")).Replace(buildScript)
	cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "DIGEST=" + digestA, "TAG=" + tag, "CLOSED=" + dir, "CHECK=true", "DOCKERFILE=FROM a",
		"MEMORY=1m", "ADD_HOSTS=", "NO_CACHE=", "HTTP_PROXY=", "HTTPS_PROXY=", "NO_PROXY=", "BASE=base:1", "BASE_COPY=10.43.250.250:5000/remote-agents/base:1"}
	if said, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, said)
	}
	if got, _ := os.ReadFile(out); string(got) != digestA+"\n"+digestA+"\n" {
		t.Fatalf("digests: %q", got)
	}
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
	if _, err := k.BuildImage(context.Background(), withRegistry(t, k, fake, digestA, digestA), &log); err != nil {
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

	k.cfg.Registry, k.cfg.RegistryIP = "10.43.250.250:5000", "10.43.250.250"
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
	// O cluster soma os volumes temporários ao que os contêineres gravam, e compara com o
	// limite deles: abaixo do tamanho do volume, despejaria o build no meio.
	resources, volumes := dockerd["resources"].(map[string]any), spec["volumes"].([]any)
	limit := resources["limits"].(map[string]any)["ephemeral-storage"]
	if limit != buildDisk || resources["requests"].(map[string]any)["ephemeral-storage"] != dockerScratch {
		t.Fatalf("disco do build: %v", resources)
	}
	if disk := volumes[1].(map[string]any)["emptyDir"].(map[string]any)["sizeLimit"]; gigabytes(t, limit) <= gigabytes(t, disk) {
		t.Fatalf("o limite do pod (%v) não cobre o disco do dockerd (%v)", limit, disk)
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

func gigabytes(t *testing.T, size any) int {
	t.Helper()
	n, err := strconv.Atoi(strings.TrimSuffix(size.(string), "Gi"))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func dockerdEnv(c map[string]any) string {
	var out []string
	for _, e := range c["env"].([]any) {
		e := e.(map[string]any)
		out = append(out, e["name"].(string)+"="+e["value"].(string))
	}
	return strings.Join(out, " ")
}

// cancelOnWrite cancela o pedido na primeira linha da saída.
type cancelOnWrite func()

func (c cancelOnWrite) Write(p []byte) (int, error) { c(); return len(p), nil }

func TestKubernetesCancelarOBuildApagaOPod(t *testing.T) {
	k, fake := setupBuilder(t)
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := k.BuildImage(ctx, withRegistry(t, k, fake, digestA, digestA), cancelOnWrite(cancel)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelado no meio: %v", err)
	}
	if !slices.ContainsFunc(fake.calls, func(c string) bool { return strings.HasPrefix(c, "DELETE pods/ra-build-") }) {
		t.Fatalf("o pod ficou para trás: %v", fake.calls)
	}
}

func TestKubernetesBuildExplicaAsFalhas(t *testing.T) {
	for code, want := range map[int]string{42: "partir da imagem base", 43: "recusou a imagem", 2: "código 2"} {
		k, fake := setupBuilder(t)
		fake.exitCode = code
		if _, err := k.BuildImage(context.Background(), buildReq, &strings.Builder{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("código %d: %v", code, err)
		}
	}
	k, fake := setupBuilder(t)
	fake.waiting = "ErrImagePull"
	if _, err := k.BuildImage(context.Background(), buildReq, &strings.Builder{}); err == nil || !strings.Contains(err.Error(), "não iniciou") {
		t.Fatalf("imagem que não baixa: %v", err)
	}
	fake.waiting, fake.failCall = "", "POST pods"
	if _, err := k.BuildImage(context.Background(), buildReq, &strings.Builder{}); err == nil {
		t.Fatal("criar o pod falhou")
	}
	k.cfg.Registry = ""
	if _, err := k.BuildImage(context.Background(), buildReq, &strings.Builder{}); k.CanBuild() || !errors.Is(err, ErrDockerUnavailable) {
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
			w.Header().Set("Docker-Content-Digest", digestA)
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
	want := []string{"HEAD /v2/remote-agents/blueprint-a/manifests/1", "DELETE /v2/remote-agents/blueprint-a/manifests/" + digestA}
	if !slices.Equal(calls, want) {
		t.Fatalf("chamadas: %v", calls)
	}
	// O mesmo conteúdo com outro nome, usado por digest, também fica.
	exact := kubeSpec
	exact.SandboxID, exact.Image = "sbx-digest", k.ImageRef(k.ImageName("remote-agents/blueprint-b:1"), digestA)
	if _, err := k.Create(ctx, exact); err != nil {
		t.Fatal(err)
	}
	for _, image := range []string{"remote-agents/blueprint-a:1", "remote-agents/blueprint-b:1"} {
		if err := k.RemoveImage(ctx, k.ImageName(image)); !errors.Is(err, ErrInUse) {
			t.Fatalf("%s em uso pelo digest: %v", image, err)
		}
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
