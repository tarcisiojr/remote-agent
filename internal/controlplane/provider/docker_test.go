package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	output    string // o que os containers escrevem
	nextID    int
	missingID string
	// named são os containers achados pelo nome; lost, os volumes que não existem.
	named map[string]map[string]any
	lost  map[string]bool
	// born são os volumes que nasceram durante o teste. Os outros já existiam, sem
	// rótulos, como os que uma cópia restaurou.
	born map[string]map[string]any
	// containers são os criados, por ID; names, o ID de cada nome.
	containers map[string]map[string]any
	names      map[string]string
	// beforeCreate roda antes de cada container ser criado.
	beforeCreate func()
}

// had diz que o volume já existia, com os rótulos que a plataforma põe.
func (f *fakeDocker) had(name, sandbox string) {
	f.born[name] = map[string]any{"CreatedAt": "antes", "Labels": map[string]string{"remote-agents.sandbox": sandbox}}
}

// bear cria o volume que falta; o que existe fica como está.
func (f *fakeDocker) bear(name string, labels any) {
	if f.lost[name] {
		delete(f.lost, name)
		f.born[name] = map[string]any{"CreatedAt": "agora", "Labels": labels}
	}
}

// mount faz como o Docker: o volume citado que não existe é criado, vazio, sem
// aviso. Em Binds, nasce sem rótulos; em Mounts, com os que o pedido trouxer.
func (f *fakeDocker) mount(container map[string]any) {
	host, _ := container["HostConfig"].(map[string]any)
	binds, _ := host["Binds"].([]any)
	for _, bind := range binds {
		name, _, _ := strings.Cut(bind.(string), ":")
		f.bear(name, nil)
	}
	mounts, _ := host["Mounts"].([]any)
	for _, m := range mounts {
		if m := m.(map[string]any); m["Type"] == "volume" {
			options, _ := m["VolumeOptions"].(map[string]any)
			f.bear(m["Source"].(string), options["Labels"])
		}
	}
}

func newFakeDocker() *fakeDocker {
	return &fakeDocker{bodies: map[string]map[string]any{}, running: map[string]bool{}, named: map[string]map[string]any{}, lost: map[string]bool{}, born: map[string]map[string]any{},
		containers: map[string]map[string]any{}, names: map[string]string{}}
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
		f.bear(f.bodies[call]["Name"].(string), f.bodies[call]["Labels"])
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	case call == "POST /containers/create":
		if f.beforeCreate != nil {
			f.beforeCreate()
		}
		f.mount(f.bodies[call])
		f.nextID++
		id := "c" + string(rune('0'+f.nextID))
		f.containers[id], f.names[r.URL.Query().Get("name")] = f.bodies[call], id
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": id})
	case strings.HasSuffix(r.URL.Path, "/start"):
		id := strings.Split(r.URL.Path, "/")[2]
		if f.running[id] {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		f.running[id] = true
		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(r.URL.Path, "/update"):
		_, _ = w.Write([]byte(`{"Warnings":[]}`))
	case strings.HasSuffix(r.URL.Path, "/stop"):
		f.running[strings.Split(r.URL.Path, "/")[2]] = false
		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(r.URL.Path, "/logs"):
		_, _ = w.Write(append([]byte{1, 0, 0, 0, 0, 0, 0, byte(len(f.output))}, f.output...))
	case strings.HasSuffix(r.URL.Path, "/wait"):
		_ = json.NewEncoder(w).Encode(map[string]int{"StatusCode": f.exitCode})
	case strings.HasPrefix(call, "GET /volumes/") && !f.lost[strings.TrimPrefix(r.URL.Path, "/volumes/")]:
		v := f.born[strings.TrimPrefix(r.URL.Path, "/volumes/")]
		if v == nil {
			v = map[string]any{"CreatedAt": "antes"}
		}
		_ = json.NewEncoder(w).Encode(v)
	case strings.HasPrefix(call, "GET /volumes/"):
		w.WriteHeader(http.StatusNotFound)
	case strings.HasPrefix(call, "GET /containers/ra-"):
		name := strings.Split(r.URL.Path, "/")[2]
		found := f.named[name]
		if c := f.containers[f.names[name]]; found == nil && c != nil {
			found = map[string]any{"Id": f.names[name], "Config": map[string]any{"Labels": c["Labels"]}}
		}
		if found == nil {
			w.WriteHeader(http.StatusNotFound)
		}
		_ = json.NewEncoder(w).Encode(found)
	case strings.HasSuffix(r.URL.Path, "/json"):
		id := strings.Split(r.URL.Path, "/")[2]
		running, started := f.running[id]
		info := map[string]any{"State": map[string]any{"Running": running, "Status": "exited"}}
		if c := f.containers[id]; c != nil {
			info["Config"], info["HostConfig"] = map[string]any{"Labels": c["Labels"]}, c["HostConfig"]
			if !started {
				info["State"] = map[string]any{"Running": false, "Status": "created"}
			}
		}
		_ = json.NewEncoder(w).Encode(info)
	case r.Method == http.MethodDelete:
		if name, ok := strings.CutPrefix(r.URL.Path, "/volumes/"); ok {
			f.lost[name] = true
			delete(f.born, name)
		}
		if id, ok := strings.CutPrefix(r.URL.Path, "/containers/"); ok {
			delete(f.containers, id)
		}
		w.WriteHeader(http.StatusNoContent)
	case call == "POST /images/prune" && strings.Contains(r.URL.Query().Get("filters"), "remote-agents.install-stage"):
		_, _ = w.Write([]byte(`{"ImagesDeleted":[]}`))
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
		SandboxID: "sbx-abc", OwnerID: "u1", Image: "img:dev", HelperImage: "img:dev", MemoryMB: 1024, CPUs: 3, Network: "net",
		Env:             map[string]string{"B": "2", "A": "1"},
		WorkspaceVolume: "ra-ws-sbx-abc", WorkspaceMount: "/home/dev/workspace",
		HomeVolume: "ra-cfg-sbx-abc", HomeMount: "/home/dev/.agent-home", LoginVolume: "ra-home-u1", LoginMount: "/home/dev/.agent-login",
	}
}

func TestSandboxSemOLoginDaPessoa(t *testing.T) {
	d, fake := setup(t)
	trial := spec()
	trial.LoginVolume = ""
	if _, err := d.Create(context.Background(), trial); err != nil {
		t.Fatal(err)
	}
	if binds := fake.bodies["POST /containers/create"]["HostConfig"].(map[string]any)["Binds"].([]any); len(binds) != 1 {
		t.Fatalf("binds: %v", binds)
	}

	k, cluster := setupKube(t)
	pod := kubeSpec
	pod.LoginVolume = ""
	ref, err := k.Create(context.Background(), pod)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(cluster.objects["statefulsets/"+ref]); strings.Contains(string(raw), "/login") || strings.Contains(string(raw), "ra-home-u1") {
		t.Fatalf("o login não deveria ser montado: %s", raw)
	}
}

func TestCreateMontaContainerSeguroEIniciado(t *testing.T) {
	d, fake := setup(t)
	withAgent := spec()
	withAgent.Agents, withAgent.Browser = []AgentImage{{ID: "acme", Image: "remote-agents/agent-acme:1"}}, "remote-agents/browser:1"
	ref, err := d.Create(context.Background(), withAgent)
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
	if hc["NetworkMode"] != "net" || hc["Memory"].(float64) != 1024<<20 || hc["CpuQuota"].(float64) != 3*hc["CpuPeriod"].(float64) || hc["Init"] != true {
		t.Fatalf("host config: %v", hc)
	}
	if caps := hc["CapDrop"].([]any); caps[0] != "ALL" {
		t.Fatalf("deveria remover todas as capabilities: %v", caps)
	}
	binds := hc["Binds"].([]any)
	if binds[0] != "ra-cfg-sbx-abc:/home/dev/.agent-home" || binds[1] != "ra-home-u1:/home/dev/.agent-login" {
		t.Fatalf("binds: %v", binds)
	}
	mounts := hc["Mounts"].([]any)
	if m := mounts[0].(map[string]any); m["Type"] != "volume" || m["Source"] != "ra-ws-sbx-abc" || m["Target"] != "/home/dev/workspace" || m["ReadOnly"] != false {
		t.Fatalf("workspace: %v", m)
	}
	if m := mounts[1].(map[string]any); len(mounts) != 3 || m["Type"] != "image" || m["Source"] != "remote-agents/agent-acme:1" ||
		m["Target"] != "/opt/agents/acme" || m["ReadOnly"] != true {
		t.Fatalf("o agente é montado só para leitura: %v", mounts)
	}
	if m := mounts[2].(map[string]any); m["Type"] != "image" || m["Source"] != "remote-agents/browser:1" || m["Target"] != "/opt/browser" || m["ReadOnly"] != true {
		t.Fatalf("o navegador é montado só para leitura: %v", m)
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
	// A que será salva de novo só nasce se couberem as duas cópias.
	fake.exitCode, s.TemplateRoom = noSpaceExit, 2
	if _, err := d.Create(context.Background(), s); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("sem espaço: %v", err)
	}
	if cmd := fmt.Sprint(fake.bodies["POST /containers/create"]["Cmd"]); !strings.Contains(cmd, "need * 2 + ") {
		t.Fatalf("confere antes de copiar: %s", cmd)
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
	if err := d.Start(ctx, ref, Size{}); err != nil { // já rodando: 304 conta como sucesso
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

func TestSnapshotVolume(t *testing.T) {
	ctx := context.Background()
	d, fake := setup(t)
	if err := d.SnapshotVolume(ctx, "img", "ws", "tpl"); err != nil {
		t.Fatal(err)
	}
	if fake.has("DELETE /volumes/tpl") {
		t.Fatal("o volume do blueprint deveria ficar")
	}
	for code, want := range map[int]string{credentialsExit: "credencial", noSpaceExit: "não há espaço", 1: "código 1"} {
		d, fake := setup(t)
		fake.exitCode = code
		err := d.SnapshotVolume(ctx, "img", "ws", "tpl")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("código %d: %v", code, err)
		}
		if errors.Is(err, ErrCredentialsFound) != (code == credentialsExit) || !fake.has("DELETE /volumes/tpl") {
			t.Fatalf("código %d: %v, chamadas %v", code, err, fake.calls)
		}
	}
	for _, path := range []string{"POST /volumes/create", "POST /containers/create", "POST /containers/c1/start", "POST /containers/c1/wait"} {
		d, fake := setup(t)
		fake.failPath = path
		if err := d.SnapshotVolume(ctx, "img", "ws", "tpl"); err == nil {
			t.Errorf("%s: a falha deveria propagar", path)
		}
	}
}

// TestScanScript roda o script real sobre diretórios de exemplo.
func TestScanScript(t *testing.T) {
	tests := []struct {
		file, content string
		blocked       bool
	}{
		{"src/main.go", "package main", false},
		{".env.example", "API_TOKEN=troque", false},
		{".env", "PORT=3000\nAPI_TOKEN=\n", false},
		{"node_modules/x/.env", "API_TOKEN=abc", false},
		{".env", "API_TOKEN=abc123", true},
		{"app/.npmrc", "//registry.npmjs.org/:_authToken=npm_abc", true},
		{"app/.npmrc", "//registry.npmjs.org/:_authToken=${NPM_TOKEN}", false},
		{".ssh/id_ed25519", "x", true},
		{".git-credentials", "x", true},
		{"home/.claude/.credentials.json", "{}", true},
		{"home/.aws/credentials", "x", true},
		{".git/config", "[remote \"origin\"]\n\turl = https://git.example.com/acme/api.git\n", false},
		{".git/config", "\turl = https://git@git.example.com/acme/api.git\n\turl = ssh://git@git.example.com:22/acme/api\n\turl = git@git.example.com:acme/api\n", false},
		{".git/config", "\turl = https://ana:abc123@git.example.com/acme/api.git\n", true},
		{".git/config", "\turl = https://" + strings.Repeat("a", 40) + "@git.example.com/acme/api.git\n", true},
		{".git/config", "[http \"https://git.example.com/\"]\n\textraheader = AUTHORIZATION: basic eA==\n", true},
		{".git/config", "[credential]\n\thelper = \"!f() { echo password=abc; }; f\"\n", true},
		{"vendor/lib/.git/config", "\turl = https://ana:abc123@git.example.com/acme/lib.git\n", true},
		{".git/modules/lib/config", "\turl = https://ana:abc123@git.example.com/acme/lib.git\n", true},
		{"config", "url = https://ana:abc123@db.example.com\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.file+"="+tt.content, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, tt.file)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", strings.Replace(scanScript, "cd /from", "cd '"+dir+"'", 1)+"exit 0")
			out, _ := cmd.CombinedOutput()
			if code := cmd.ProcessState.ExitCode(); (code == credentialsExit) != tt.blocked || (code != 0 && code != credentialsExit) {
				t.Fatalf("código %d, bloquear=%v: %s", code, tt.blocked, out)
			}
		})
	}
}

// TestSpaceScript roda o script real, com um disco do tamanho que cada caso diz.
func TestSpaceScript(t *testing.T) {
	bin := t.TempDir()
	for name, script := range map[string]string{
		"du": `echo "$NEED	/from"`,
		"df": `printf 'Filesystem 1024-blocks Used Available Capacity Mounted\n/dev/sda1   100  50  %s  50%% /to\n' "$FREE"`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		need, free   string
		margin, want int
		copies       int
	}{
		{"100", "200", 0, 0, 0}, {"200", "200", 0, 0, 0}, {"201", "200", 0, noSpaceExit, 0}, {"150", "200", 60, noSpaceExit, 0}, {"150", "", 0, 0, 0}, {"", "200", 0, 0, 0}, {"150", "-", 0, 0, 0},
		{"100", "200", 0, 0, 2}, {"100", "200", 1, noSpaceExit, 2}, {"101", "200", 0, noSpaceExit, 2},
	} {
		cmd := exec.Command("sh", "-c", spaceScript(max(c.copies, 1), c.margin))
		cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "NEED=" + c.need, "FREE=" + c.free}
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != c.want {
			t.Errorf("%+v: código %d: %s", c, code, out)
		}
	}
}

func TestTamanhoDoVolume(t *testing.T) {
	ctx := context.Background()
	d, fake := setup(t)
	fake.output = "3072\n"
	if size, err := d.VolumeSize(ctx, "img", "tpl"); err != nil || size != 3<<20 {
		t.Fatalf("no Docker, o que ele ocupa: %d %v", size, err)
	}
	host := fake.bodies["POST /containers/create"]["HostConfig"].(map[string]any)
	if host["Binds"] != nil || host["NetworkMode"] != "none" || !fake.has("DELETE /containers/c1") {
		t.Fatalf("só lê, sem rede, e sai: %v %v", host, fake.calls)
	}
	fake.output = "?"
	if _, err := d.VolumeSize(ctx, "img", "tpl"); err == nil {
		t.Fatal("sem um número, não há tamanho")
	}
	fake.failPath = "GET /containers/c3/logs"
	if _, err := d.VolumeSize(ctx, "img", "tpl"); err == nil {
		t.Fatal("sem a saída, não há tamanho")
	}
	fake.lost["foi"] = true
	if _, err := d.VolumeSize(ctx, "img", "foi"); !errors.Is(err, ErrVolumeMissing) {
		t.Fatalf("volume que não existe: %v", err)
	}

	k, cluster := setupKube(t)
	if err := k.ensureClaim(ctx, "tpl", "10Gi", "ReadWriteOnce", nil); err != nil {
		t.Fatal(err)
	}
	if size, err := k.VolumeSize(ctx, "img", "tpl"); err != nil || size != 10<<30 {
		t.Fatalf("no Kubernetes, o que ele reserva: %d %v", size, err)
	}
	if _, err := k.VolumeSize(ctx, "img", "foi"); !errors.Is(err, ErrVolumeMissing) {
		t.Fatalf("volume que não existe: %v", err)
	}
	cluster.failCall = "GET persistentvolumeclaims"
	if _, err := k.VolumeSize(ctx, "img", "tpl"); err == nil || errors.Is(err, ErrVolumeMissing) {
		t.Fatalf("cluster fora do ar: %v", err)
	}
	for in, want := range map[string]int64{"500M": 5e8, "1.5Gi": 3 << 29, "1024": 1024, "1Ti": 1 << 40} {
		if got, err := quantity(in); err != nil || got != want {
			t.Errorf("%s: %d %v", in, got, err)
		}
	}
	for _, in := range []string{"", "Gi", "1Xi"} {
		if _, err := quantity(in); err == nil {
			t.Errorf("%q deveria ser recusado", in)
		}
	}
}

func TestDockerLocalRecusaDockerNaSandbox(t *testing.T) {
	if _, err := (&Docker{}).Create(context.Background(), Spec{SandboxID: "sbx-1", Docker: true}); !errors.Is(err, ErrDockerUnavailable) {
		t.Fatalf("sem microVM, o Docker da sandbox alcançaria o host: %v", err)
	}
}

func TestRetomarComOutroTamanho(t *testing.T) {
	d, fake := setup(t)
	ctx := context.Background()
	ref, _ := d.Create(ctx, spec())
	if err := errors.Join(d.Stop(ctx, ref), d.Start(ctx, ref, Size{MemoryMB: 4096, CPUs: 2})); err != nil {
		t.Fatal(err)
	}
	body := fake.bodies["POST /containers/"+ref+"/update"]
	if body["Memory"].(float64) != 4096<<20 || body["MemorySwap"].(float64) != 8192<<20 || body["CpuQuota"].(float64) != 2*body["CpuPeriod"].(float64) {
		t.Fatalf("corpo: %v", body)
	}
	if update, start := slices.Index(fake.calls, "POST /containers/"+ref+"/update"), len(fake.calls)-1; update != start-1 {
		t.Fatalf("os recursos mudam antes de ligar: %v", fake.calls)
	}
}
