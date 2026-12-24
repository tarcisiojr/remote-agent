package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeKube imita as rotas da API do Kubernetes usadas pelo provider.
type fakeKube struct {
	mu         sync.Mutex
	objects    map[string]map[string]any
	calls      []string
	auth       string
	failCall   string
	noRoom     bool
	noSnapshot bool
	exitCode   int
	message    string // o que o build deixou em /dev/termination-log
	log        string // a saída do pod, se não for a de um build
	// created recebe cada objeto criado.
	created func(map[string]any)
	// waiting simula um container que não sai do lugar por esse motivo.
	waiting string
	patched any // último corpo de PATCH
	resized any // último strategic merge: os recursos
	// leaving mantém os pods em encerramento.
	leaving bool
}

func (f *fakeKube) reply(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeKube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path[strings.Index(r.URL.Path, "/namespaces/ns/")+len("/namespaces/ns/"):]
	call := r.Method + " " + path
	f.calls = append(f.calls, call)
	f.auth = r.Header.Get("Authorization")
	if f.failCall != "" && strings.HasPrefix(call, f.failCall) {
		f.reply(w, http.StatusForbidden, map[string]string{"message": "falha simulada"})
		return
	}
	var body map[string]any
	if data, _ := io.ReadAll(r.Body); len(data) > 0 {
		_ = json.Unmarshal(data, &body)
	}
	if r.Method == http.MethodGet && (path == "statefulsets" || path == "pods") {
		items := []any{}
		for p, o := range f.objects {
			if strings.HasPrefix(p, path+"/") {
				items = append(items, o)
			}
		}
		f.reply(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	obj, exists := f.objects[path]
	if pod, ok := strings.CutSuffix(path, "/log"); ok && f.objects[pod] != nil {
		if f.log != "" {
			_, _ = io.WriteString(w, f.log)
			return
		}
		_, _ = io.WriteString(w, "Step 1/2 : FROM base\nStep 2/2 : RUN make\n")
		return
	}
	switch r.Method {
	case http.MethodPost:
		path += "/" + body["metadata"].(map[string]any)["name"].(string)
		if _, dup := f.objects[path]; dup {
			f.reply(w, http.StatusConflict, map[string]string{"reason": "AlreadyExists"})
			return
		}
		f.objects[path] = body
		if f.created != nil {
			f.created(body)
		}
		f.sync()
		f.reply(w, http.StatusCreated, body)
		return
	case http.MethodPatch:
		if r.Header.Get("Content-Type") == "application/strategic-merge-patch+json" {
			f.resized = body
			break
		}
		f.patched = body
		if exists && r.Header.Get("Content-Type") == "application/merge-patch+json" {
			obj["spec"].(map[string]any)["replicas"] = body["spec"].(map[string]any)["replicas"]
		}
	case http.MethodDelete:
		delete(f.objects, path)
	}
	f.sync()
	if !exists {
		f.reply(w, http.StatusNotFound, map[string]string{"reason": "NotFound"})
		return
	}
	f.reply(w, http.StatusOK, obj)
}

// sync faz o papel dos controladores: pods acompanham os StatefulSets.
func (f *fakeKube) sync() {
	for path, obj := range f.objects {
		if strings.HasPrefix(path, "volumesnapshots/") {
			obj["status"] = map[string]any{"readyToUse": !f.noSnapshot}
		}
		name, isPod := strings.CutPrefix(path, "pods/")
		if isPod && strings.HasPrefix(name, "ra-helper-") {
			phase := "Succeeded"
			if f.exitCode != 0 {
				phase = "Failed"
			}
			obj["status"] = map[string]any{"phase": phase, "containerStatuses": []any{
				map[string]any{"state": map[string]any{"terminated": map[string]any{"exitCode": f.exitCode, "message": f.message}}}}}
		} else if isPod && (strings.HasPrefix(name, "ra-build-") || strings.HasPrefix(name, "ra-scan-")) {
			state := map[string]any{"terminated": map[string]any{"exitCode": f.exitCode, "message": f.message}}
			if f.waiting != "" {
				state = map[string]any{"waiting": map[string]any{"reason": f.waiting, "message": "detalhe"}}
			}
			// O dockerd continua rodando depois do build; o pod do verificador só tem um
			// contêiner, e a fase dele acaba junto.
			phase, statuses := "Running", []any{map[string]any{"name": "build", "state": state}}
			switch {
			case strings.HasPrefix(name, "ra-build-"):
				statuses = append(statuses, map[string]any{"name": "dockerd", "state": map[string]any{"running": map[string]any{}}})
			case f.waiting != "":
				phase = "Pending"
			case f.exitCode != 0:
				phase = "Failed"
			default:
				phase = "Succeeded"
			}
			obj["status"] = map[string]any{"phase": phase, "containerStatuses": statuses}
		} else if isPod && f.objects["statefulsets/"+strings.TrimSuffix(name, "-0")] == nil {
			delete(f.objects, path)
		}
		if set, ok := strings.CutPrefix(path, "statefulsets/"); ok {
			replicas := obj["spec"].(map[string]any)["replicas"].(float64)
			obj["status"] = map[string]any{"readyReplicas": replicas}
			if replicas == 0 {
				delete(f.objects, "pods/"+set+"-0")
				continue
			}
			status := map[string]any{"ready": f.waiting == ""}
			if f.waiting != "" {
				status["state"] = map[string]any{"waiting": map[string]any{"reason": f.waiting, "message": "detalhe"}}
			}
			f.objects["pods/"+set+"-0"] = map[string]any{"status": map[string]any{"containerStatuses": []any{status}}}
			if f.leaving {
				f.objects["pods/"+set+"-0"]["metadata"] = map[string]any{"deletionTimestamp": "2026-01-02T03:04:05Z"}
			}
			if f.noRoom {
				f.objects["pods/"+set+"-0"] = map[string]any{"status": map[string]any{"conditions": []any{
					map[string]any{"type": "PodScheduled", "reason": "Unschedulable", "message": "Insufficient memory"}}}}
			}
		}
	}
}

func (f *fakeKube) has(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.objects[path] != nil
}

func setupKube(t *testing.T) (*Kubernetes, *fakeKube) {
	t.Helper()
	fake := &fakeKube{objects: map[string]map[string]any{}}
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("segredo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	k := NewKubernetes(KubernetesConfig{URL: ts.URL + "/", Namespace: "ns", TokenFile: token, RuntimeClass: "kata", ImagePullSecret: "registry", StorageClass: "rapido", StartTimeout: 5 * time.Second}, ts.Client())
	k.poll = time.Millisecond
	k.cfg.Hosts = []string{"relay.ra.svc"}
	k.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.43.0.7")}, nil
	}
	return k, fake
}

var kubeSpec = Spec{
	SandboxID: "sbx-1", OwnerID: "u1", Image: "img", MemoryMB: 2048, CPUs: 3, Env: map[string]string{"AGENTD_TOKEN": "tok-secreto"},
	WorkspaceVolume: "ra-ws-sbx-1", WorkspaceMount: "/ws", HomeVolume: "ra-cfg-sbx-1", HomeMount: "/home", LoginVolume: "ra-home-u1", LoginMount: "/login",
}

func TestKubernetesCicloDeVida(t *testing.T) {
	ctx := context.Background()
	k, fake := setupKube(t)
	withAgent := kubeSpec
	withAgent.Agents, withAgent.Browser = []AgentImage{{ID: "acme", Image: "10.43.250.250:5000/remote-agents/agent-acme:1"}}, "remote-agents/browser:1"
	ref, err := k.Create(ctx, withAgent)
	if err != nil || ref != "ra-sbx-1" {
		t.Fatalf("Create = %q, %v", ref, err)
	}
	if fake.auth != "Bearer segredo" {
		t.Fatalf("autorização = %q", fake.auth)
	}
	raw, _ := json.Marshal(fake.objects["statefulsets/"+ref])
	set := string(raw)
	for _, want := range []string{
		`"runAsNonRoot":true`, `"drop":["ALL"]`, `"allowPrivilegeEscalation":false`, `"type":"RuntimeDefault"`,
		`"automountServiceAccountToken":false`, `"runtimeClassName":"kata"`, `"imagePullSecrets":[{"name":"registry"}]`, `"cpu":"3"`, `"memory":"2048Mi"`, `"claimName":"ra-home-u1"`,
		`"secretRef":{"name":"ra-sbx-1"}`, `"dnsPolicy":"None"`, `"hostAliases":[{"hostnames":["relay.ra.svc"],"ip":"10.43.0.7"}]`,
		`{"image":{"pullPolicy":"IfNotPresent","reference":"10.43.250.250:5000/remote-agents/agent-acme:1"},"name":"agent-acme"}`,
		`{"mountPath":"/opt/agents/acme","name":"agent-acme","readOnly":true}`,
		`{"image":{"pullPolicy":"IfNotPresent","reference":"remote-agents/browser:1"},"name":"browser"}`,
		`{"mountPath":"/opt/browser","name":"browser","readOnly":true}`,
	} {
		if !strings.Contains(set, want) {
			t.Errorf("faltou %s em %s", want, set)
		}
	}
	if strings.Contains(set, "tok-secreto") {
		t.Error("credenciais não podem aparecer na definição do pod")
	}

	running := func(want bool) {
		t.Helper()
		if got, err := k.Running(ctx, ref); err != nil || got != want {
			t.Fatalf("Running = %v, %v; esperado %v", got, err, want)
		}
	}
	running(true)
	if err := k.Stop(ctx, ref); err != nil {
		t.Fatal(err)
	}
	running(false)
	if err := k.Start(ctx, ref, Size{}); err != nil {
		t.Fatal(err)
	}
	running(true)
	if err := k.Delete(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if fake.has("secrets/"+ref) || fake.has("pods/"+ref+"-0") || !fake.has("persistentvolumeclaims/ra-ws-sbx-1") {
		t.Fatalf("objetos restantes: %v", fake.objects)
	}
	if err := k.DeleteVolume(ctx, "ra-ws-sbx-1"); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"Delete": k.Delete(ctx, ref), "DeleteVolume": k.DeleteVolume(ctx, "ra-ws-sbx-1"), "Start": k.Start(ctx, ref, Size{}), "Stop": k.Stop(ctx, ref),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s de algo inexistente: %v", name, err)
		}
	}
	// A home do usuário já existe e é reaproveitada.
	if _, err := k.Create(ctx, kubeSpec); err != nil {
		t.Fatal(err)
	}
}

func TestKubernetesAtualizaOsEnderecosAoRetomar(t *testing.T) {
	ctx := context.Background()
	k, fake := setupKube(t)
	ref, err := k.Create(ctx, kubeSpec)
	if err != nil {
		t.Fatal(err)
	}
	k.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.43.0.9")}, nil
	}
	if err := errors.Join(k.Stop(ctx, ref), k.Start(ctx, ref, Size{})); err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(fake.patched); !strings.Contains(string(raw), `"ip":"10.43.0.9"`) {
		t.Fatalf("patch: %s", raw)
	}
	k.lookup = func(context.Context, string, string) ([]netip.Addr, error) { return nil, errors.New("sem DNS") }
	if err := k.Start(ctx, ref, Size{}); err == nil || !strings.Contains(err.Error(), "resolvendo relay.ra.svc") {
		t.Errorf("Start: %v", err)
	}
	calls := len(fake.calls)
	if _, err := k.Create(ctx, kubeSpec); err == nil || len(fake.calls) != calls {
		t.Errorf("Create sem os endereços não pode criar nada: %v", err)
	}
}

func TestKubernetesComDocker(t *testing.T) {
	ctx := context.Background()
	spec := kubeSpec
	spec.Docker = true
	spec.Env = map[string]string{"AGENTD_TOKEN": "tok-secreto", "HTTPS_PROXY": "http://egress:3128"}

	for name, cfg := range map[string]func(*KubernetesConfig){
		"sem microVM":           func(c *KubernetesConfig) { c.RuntimeClass, c.DockerImage = "", "dockerd:1" },
		"sem imagem de dockerd": func(c *KubernetesConfig) { c.DockerImage = "" },
	} {
		k, fake := setupKube(t)
		cfg(&k.cfg)
		if _, err := k.Create(ctx, spec); !errors.Is(err, ErrDockerUnavailable) || len(fake.calls) != 0 {
			t.Errorf("%s: %v %v", name, err, fake.calls)
		}
	}

	k, fake := setupKube(t)
	k.cfg.DockerImage = "dockerd:1"
	ref, err := k.Create(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	set := fake.objects["statefulsets/"+ref]["spec"].(map[string]any)
	pod := set["template"].(map[string]any)["spec"].(map[string]any)
	text := func(v any) string { raw, _ := json.Marshal(v); return string(raw) }
	containers := pod["containers"].([]any)
	agent, dockerd := text(containers[0]), text(containers[1])
	for _, want := range []string{`"allowPrivilegeEscalation":false`, `"drop":["ALL"]`, `"value":"unix:///run/docker/docker.sock"`, `"cpu":"1500m"`, `"memory":"1024Mi"`} {
		if !strings.Contains(agent, want) {
			t.Errorf("agente sem %s: %s", want, agent)
		}
	}
	for _, want := range []string{`"image":"dockerd:1"`, `"privileged":true`, `"value":"http://egress:3128"`, `"mountPath":"/ws"`} {
		if !strings.Contains(dockerd, want) {
			t.Errorf("dockerd sem %s: %s", want, dockerd)
		}
	}
	if strings.Contains(agent, "privileged") || strings.Contains(dockerd, "secretRef") || strings.Contains(dockerd, "/home") {
		t.Errorf("só o dockerd é privilegiado, e ele não recebe credenciais:\n%s\n%s", agent, dockerd)
	}
	if pod["runtimeClassName"] != "kata" || !strings.Contains(text(set["volumeClaimTemplates"]), `"storage":"20Gi"`) ||
		!strings.Contains(text(set["persistentVolumeClaimRetentionPolicy"]), `"whenDeleted":"Delete"`) {
		t.Errorf("definição: %s", text(set))
	}
	if !strings.Contains(dockerd, `"ephemeral-storage":"1Gi"`) || strings.Contains(dockerd, "MAX_DISK_MB") {
		t.Errorf("disco do dockerd: %s", dockerd)
	}
}

func TestKubernetesReservaAMemoriaDaMicroVM(t *testing.T) {
	for runtime, want := range map[string]string{"kata": "2048Mi", "": "1024Mi"} {
		k := NewKubernetes(KubernetesConfig{RuntimeClass: runtime}, nil)
		if got := k.memoryRequest(2048); got != want {
			t.Errorf("%q: %s", runtime, got)
		}
	}
}

func TestKubernetesLimitaODisco(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		diskGB            int
		docker            bool
		workspace, images string
	}{
		{0, false, "20Gi", ""},
		{40, false, "40960Mi", ""},
		{0, true, "20Gi", "20Gi"},
		{25, true, "12800Mi", "12800Mi"}, // metade para cada um
	} {
		k, fake := setupKube(t)
		k.cfg.DockerImage = "dockerd:1"
		spec := kubeSpec
		spec.DiskGB, spec.Docker = tc.diskGB, tc.docker
		ref, err := k.Create(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		if size, _, err := k.claim(ctx, "ra-ws-sbx-1"); err != nil || size != tc.workspace {
			t.Errorf("%+v: workspace com %q %v", tc, size, err)
		}
		set, _ := json.Marshal(fake.objects["statefulsets/"+ref])
		if tc.docker && !strings.Contains(string(set), `"storage":"`+tc.images+`"`) {
			t.Errorf("%+v: %s", tc, set)
		}
		if limited := strings.Contains(string(set), `{"name":"MAX_DISK_MB","value":"12800"}`); limited != (tc.docker && tc.diskGB > 0) {
			t.Errorf("%+v: %s", tc, set)
		}
		// A cópia cabe no destino porque ele tem o tamanho da origem.
		if err := k.SnapshotVolume(ctx, "img", "ra-ws-sbx-1", "tpl"); err != nil {
			t.Fatal(err)
		}
		if size, _, _ := k.claim(ctx, "tpl"); size != tc.workspace {
			t.Errorf("%+v: snapshot com %q", tc, size)
		}
	}
}

func TestKubernetesFalhas(t *testing.T) {
	ctx := context.Background()
	withTemplate := kubeSpec
	withTemplate.TemplateVolume = "ra-tpl-1"
	for _, call := range []string{"POST persistentvolumeclaims", "POST pods", "GET pods/ra-helper", "POST secrets", "POST statefulsets", "GET pods/ra-sbx-1-0"} {
		k, fake := setupKube(t)
		fake.objects["persistentvolumeclaims/ra-tpl-1"] = map[string]any{}
		fake.failCall = call
		if _, err := k.Create(ctx, withTemplate); err == nil || !strings.Contains(err.Error(), "falha simulada") {
			t.Errorf("%s: %v", call, err)
		}
		if call == "POST statefulsets" && fake.has("secrets/ra-sbx-1") {
			t.Error("o Secret não pode ficar órfão")
		}
	}
	for _, call := range []string{"DELETE secrets", "DELETE statefulsets"} {
		k, fake := setupKube(t)
		ref, _ := k.Create(ctx, kubeSpec)
		fake.failCall = call
		if err := k.Delete(ctx, ref); err == nil {
			t.Errorf("%s: a falha deveria propagar", call)
		}
	}

	k, fake := setupKube(t)
	fake.waiting = "ImagePullBackOff"
	if ref, err := k.Create(ctx, kubeSpec); ref == "" || err == nil || !strings.Contains(err.Error(), "ImagePullBackOff: detalhe") {
		t.Fatalf("imagem ausente: %q %v", ref, err)
	}
	k, fake = setupKube(t)
	fake.waiting = "ContainerCreating"
	k.cfg.StartTimeout = 20 * time.Millisecond
	if _, err := k.Create(ctx, kubeSpec); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("tempo esgotado: %v", err)
	}
	k, fake = setupKube(t)
	fake.noRoom = true
	k.cfg.StartTimeout = 500 * time.Millisecond // ao menos uma consulta precisa ser respondida
	if _, err := k.Create(ctx, kubeSpec); err == nil || !strings.Contains(err.Error(), "não tem espaço para a sandbox (Insufficient memory)") {
		t.Fatalf("sem espaço: %v", err)
	}
	k.cfg.TokenFile = "/nao/existe"
	if _, err := k.Running(ctx, "x"); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("sem token: %v", err)
	}
	if _, err := NewKubernetesInCluster(KubernetesConfig{}); err == nil {
		t.Fatal("fora do cluster deveria falhar")
	}
}

func TestKubernetesSnapshot(t *testing.T) {
	ctx := context.Background()
	for code, want := range map[int]string{0: "", credentialsExit: "credencial", noSpaceExit: "não há espaço", 1: "código 1"} {
		k, fake := setupKube(t)
		fake.exitCode = code
		fake.objects["persistentvolumeclaims/ws"] = map[string]any{}
		err := k.SnapshotVolume(ctx, "img", "ws", "tpl")
		if (err == nil) != (want == "") || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Fatalf("código %d: %v", code, err)
		}
		if errors.Is(err, ErrCredentialsFound) != (code == credentialsExit) || fake.has("persistentvolumeclaims/tpl") != (code == 0) {
			t.Fatalf("código %d: %v %v", code, err, fake.objects)
		}
		if slices.ContainsFunc(fake.calls, func(c string) bool { return strings.HasPrefix(c, "POST pods") }) &&
			!slices.ContainsFunc(fake.calls, func(c string) bool { return strings.HasPrefix(c, "DELETE pods/ra-helper-") }) {
			t.Fatal("o pod temporário deveria ser removido")
		}
	}
	k, fake := setupKube(t)
	if k.CopyVolume(ctx, "img", "ausente", "b") == nil || k.SnapshotVolume(ctx, "img", "ausente", "b") == nil {
		t.Fatal("sem origem não há cópia")
	}
	fake.objects["persistentvolumeclaims/a"] = map[string]any{}
	fake.exitCode = 1
	if err := k.CopyVolume(ctx, "img", "a", "b"); err == nil {
		t.Fatal("a cópia deveria falhar")
	}
	fake.failCall = "POST persistentvolumeclaims"
	if k.CopyVolume(ctx, "img", "a", "c") == nil || k.SnapshotVolume(ctx, "img", "a", "c") == nil {
		t.Fatal("sem volume não há cópia")
	}
}

func TestKubernetesCopiaInstantanea(t *testing.T) {
	ctx := context.Background()
	count := func(f *fakeKube, prefix string) (n int) {
		for _, c := range f.calls {
			if strings.HasPrefix(c, prefix) {
				n++
			}
		}
		return n
	}
	k, fake := setupKube(t)
	k.cfg.SnapshotClass = "rapida"
	if !k.InstantCopy() {
		t.Fatal("a classe de snapshot liga a cópia instantânea")
	}
	if err := k.ensureClaim(ctx, "ws", k.cfg.WorkspaceSize, "ReadWriteOnce", nil); err != nil {
		t.Fatal(err)
	}
	if err := k.SnapshotVolume(ctx, "img", "ws", "tpl"); err != nil {
		t.Fatal(err)
	}
	spec, _ := json.Marshal(fake.objects["persistentvolumeclaims/tpl"])
	if !strings.Contains(string(spec), `"name":"ra-copy-tpl"`) || !strings.Contains(string(spec), "template") || fake.has("volumesnapshots/ra-copy-tpl") {
		t.Fatalf("deveria nascer do snapshot, que sai no fim: %s", spec)
	}
	from := kubeSpec
	from.TemplateVolume = "tpl"
	if _, err := k.Create(ctx, from); err != nil || count(fake, "POST volumesnapshots") != 2 {
		t.Fatalf("a sandbox também: %v %v", err, fake.calls)
	}

	// Outro tamanho, ou um volume de antes da classe: copia os arquivos.
	from.DiskGB, from.SandboxID, from.WorkspaceVolume = 7, "sbx-2", "ws-2"
	if _, err := k.Create(ctx, from); err != nil || count(fake, "POST volumesnapshots") != 2 {
		t.Fatalf("tamanho diferente: %v", err)
	}
	fake.objects["persistentvolumeclaims/antigo"] = map[string]any{}
	if err := k.CopyVolume(ctx, "img", "antigo", "novo"); err != nil || count(fake, "POST volumesnapshots") != 2 {
		t.Fatalf("volume antigo: %v", err)
	}

	// Credencial achada na cópia: nada fica.
	fake.exitCode = credentialsExit
	if err := k.SnapshotVolume(ctx, "img", "ws", "tpl-2"); !errors.Is(err, ErrCredentialsFound) || fake.has("persistentvolumeclaims/tpl-2") {
		t.Fatalf("credencial: %v", err)
	}
	fake.exitCode = 0

	// Se a cópia instantânea falhar, os arquivos são copiados.
	pods := count(fake, "POST pods")
	fake.failCall = "POST volumesnapshots"
	if err := k.CopyVolume(ctx, "img", "ws", "reserva"); err != nil || count(fake, "POST pods") != pods+1 {
		t.Fatalf("reserva: %v", err)
	}
	fake.failCall = "GET volumesnapshots"
	if err := k.CopyVolume(ctx, "img", "ws", "reserva-2"); err != nil {
		t.Fatalf("snapshot que não fica pronto: %v", err)
	}
	// O que uma queda no meio deixou sai com o volume, mesmo que ele não tenha nascido.
	fake.failCall = ""
	fake.objects["volumesnapshots/ra-copy-caiu"] = map[string]any{}
	if err := k.DeleteVolume(ctx, "caiu"); !errors.Is(err, ErrNotFound) || fake.has("volumesnapshots/ra-copy-caiu") {
		t.Fatalf("sobra de uma queda: %v", err)
	}
	fake.failCall = "DELETE volumesnapshots"
	if err := k.DeleteVolume(ctx, "caiu"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("o snapshot que não sai fica para a próxima vez: %v", err)
	}
	fake.failCall = "DELETE persistentvolumeclaims"
	fake.objects["persistentvolumeclaims/preso"] = map[string]any{}
	fake.noSnapshot = true
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := k.CopyVolume(short, "img", "ws", "preso"); err == nil {
		t.Fatal("sem conseguir limpar, não dá para copiar")
	}
}

func TestKubernetesRetomaComOutroTamanho(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		size Size
		want []string
	}{
		"sem Docker": {Size{MemoryMB: 4096, CPUs: 2}, []string{`"name":"agentd"`, `"cpu":"2"`, `"memory":"4096Mi"`}},
		"com Docker": {Size{MemoryMB: 4096, CPUs: 2, Docker: true}, []string{`"name":"agentd"`, `"name":"dockerd"`, `"cpu":"1000m"`, `"memory":"2048Mi"`}},
	} {
		k, fake := setupKube(t)
		ref, err := k.Create(ctx, kubeSpec)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(k.Stop(ctx, ref), k.Start(ctx, ref, c.size)); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(fake.resized)
		for _, want := range c.want {
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s: falta %s em %s", name, want, raw)
			}
		}
		if strings.Contains(string(raw), "dockerd") != c.size.Docker {
			t.Errorf("%s: %s", name, raw)
		}
	}
	k, fake := setupKube(t)
	ref, _ := k.Create(ctx, kubeSpec)
	fake.failCall = "PATCH statefulsets/"
	if err := k.Start(ctx, ref, Size{MemoryMB: 1024, CPUs: 1}); err == nil || !strings.Contains(err.Error(), "mudando os recursos") {
		t.Errorf("%v", err)
	}
}
