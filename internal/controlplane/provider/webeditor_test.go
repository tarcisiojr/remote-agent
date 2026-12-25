package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var webEditorSpec = WebEditorSpec{
	ID: "wed-1", SandboxID: "sbx-1", OwnerID: "u1", Image: "editor:1", WorkspaceVolume: "ra-ws-sbx-1", WorkspaceMount: "/ws", Network: "net",
	Env: map[string]string{"AGENTD_TOKEN": "tok-secreto"}, MemoryMB: 2048, CPUs: 2, Lasts: time.Hour,
}

func TestDockerSobeOEditorAoLadoDaSandbox(t *testing.T) {
	ctx := context.Background()
	d, fake := setup(t)
	d.Instance = "acme"
	if err := d.StartWebEditor(ctx, webEditorSpec); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sem a sandbox: %v", err)
	}
	fake.named = map[string]map[string]any{"ra-sbx-1": {"Id": "da-sandbox", "Config": map[string]any{"Labels": map[string]string{"remote-agents.sandbox": "sbx-1", "remote-agents.instance": "acme"}}}}
	if err := d.StartWebEditor(ctx, webEditorSpec); err != nil {
		t.Fatal(err)
	}
	body := fake.bodies["POST /containers/create"]
	labels, _ := body["Labels"].(map[string]any)
	if labels["remote-agents.web-editor"] != "wed-1" || labels["remote-agents.web-editor-of"] != "sbx-1" || labels["remote-agents.sandbox"] != nil {
		t.Errorf("quem procura sandboxes não pode achar o editor: %v", labels)
	}
	host := body["HostConfig"].(map[string]any)
	if host["Memory"] != float64(2048<<20) || host["NetworkMode"] != "net" || body["User"] != "dev" || !reflect.DeepEqual(host["CapDrop"], []any{"ALL"}) ||
		!reflect.DeepEqual(host["SecurityOpt"], []any{"no-new-privileges:true"}) || host["PortBindings"] != nil || host["Privileged"] != nil {
		t.Errorf("isolamento: %v", host)
	}
	var targets []string
	for _, m := range host["Mounts"].([]any) {
		m := m.(map[string]any)
		targets = append(targets, m["Target"].(string))
		if m["Target"] != "/ws" && m["ReadOnly"] != true {
			t.Errorf("o editor é só leitura: %v", m)
		}
	}
	slices.Sort(targets)
	if !slices.Equal(targets, []string{"/opt/web-editor", "/ws"}) {
		t.Errorf("só o workspace e o editor: %v", targets)
	}
	if err := d.StopWebEditor(ctx, "wed-1"); err != nil || !fake.has("DELETE /containers/ra-wed-1") {
		t.Errorf("encerrar: %v", err)
	}
	fake.missingID = "ra-wed-1"
	if err := d.StopWebEditor(ctx, "wed-1"); err != nil {
		t.Errorf("o que já saiu não é erro: %v", err)
	}
}

func TestDockerNaoDeixaOEditorPelaMetade(t *testing.T) {
	d, fake := setup(t)
	fake.named = map[string]map[string]any{"ra-sbx-1": {"Id": "da-sandbox", "Config": map[string]any{"Labels": map[string]string{"remote-agents.sandbox": "sbx-1"}}}}
	for _, call := range []string{"GET /containers/da-sandbox/json", "POST /containers/create", "POST /containers/c1/start"} {
		fake.failPath = call
		if err := d.StartWebEditor(context.Background(), webEditorSpec); err == nil {
			t.Errorf("%s: devia falhar", call)
		}
	}
	if !fake.has("DELETE /containers/ra-wed-1") {
		t.Error("o que não ligou fica para trás")
	}
	fake.failPath = "DELETE /containers/"
	if err := d.StopWebEditor(context.Background(), "wed-1"); err == nil {
		t.Error("quem encerra precisa saber que ele ficou")
	}
}

func TestDockerListaOsEditoresDaInstalacao(t *testing.T) {
	inspect := http.StatusOK
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" {
			w.WriteHeader(inspect)
			_ = json.NewEncoder(w).Encode(map[string]any{"State": map[string]any{"OOMKilled": true}})
			return
		}
		label := func(id, instance string) map[string]string {
			return map[string]string{"remote-agents.web-editor": id, "remote-agents.web-editor-of": "sbx-1", "remote-agents.instance": instance}
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"Id": "1", "State": "running", "Labels": label("wed-1", "acme")},
			{"Id": "2", "State": "exited", "Labels": label("wed-2", "acme")},
			{"Id": "3", "State": "running", "Labels": label("wed-3", "outra")},
		})
	}))
	defer ts.Close()
	d := NewDockerHTTP(ts.URL, ts.Client())
	d.Instance = "acme"
	got, err := d.WebEditors(context.Background())
	want := []WebEditor{{ID: "wed-1", SandboxID: "sbx-1", Running: true}, {ID: "wed-2", SandboxID: "sbx-1", OutOfMemory: true}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v %v", got, err)
	}
	inspect = http.StatusNotFound
	if got, err := d.WebEditors(context.Background()); err != nil || len(got) != 1 {
		t.Errorf("o que saiu no meio: %+v %v", got, err)
	}
	inspect = http.StatusInternalServerError
	if _, err := d.WebEditors(context.Background()); err == nil {
		t.Error("sem saber como ele parou, é um erro")
	}
	ts.Close()
	if _, err := d.WebEditors(context.Background()); err == nil {
		t.Error("com o Docker fora do ar, é um erro")
	}
}

// kubeEditor é um cluster com a sandbox sbx-1; status é o que o pod do editor mostra.
func kubeEditor(t *testing.T, status map[string]any) (*Kubernetes, *fakeKube) {
	t.Helper()
	k, fake := setupKube(t)
	if _, err := k.Create(context.Background(), kubeSpec); err != nil {
		t.Fatal(err)
	}
	fake.created = func(o map[string]any) {
		if o["kind"] == "Pod" {
			o["status"] = status
			o["metadata"].(map[string]any)["uid"] = "uid-do-pod"
			// O fake apaga o pod sem StatefulSet.
			fake.objects["statefulsets/ra-wed-1"] = map[string]any{"spec": map[string]any{"replicas": float64(1)}}
		}
	}
	return k, fake
}

func TestKubernetesSobeOEditorNoNoDaSandbox(t *testing.T) {
	ctx := context.Background()
	k, fake := kubeEditor(t, map[string]any{"phase": "Running", "containerStatuses": []any{map[string]any{"ready": true}}})
	if err := k.StartWebEditor(ctx, webEditorSpec); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(fake.objects["pods/ra-wed-1"])
	var pod struct {
		Metadata struct{ Labels map[string]string }
		Spec     struct {
			RuntimeClassName             string
			AutomountServiceAccountToken *bool
			ActiveDeadlineSeconds        int
			RestartPolicy                string
			Affinity                     struct {
				PodAffinity struct {
					Required []struct {
						TopologyKey   string
						LabelSelector struct{ MatchLabels map[string]string }
					} `json:"requiredDuringSchedulingIgnoredDuringExecution"`
				}
			}
			Containers []struct {
				Image           string
				VolumeMounts    []struct{ Name, MountPath string }
				Env             []any
				SecurityContext struct{ AllowPrivilegeEscalation *bool }
				Resources       struct{ Limits map[string]string }
			}
		}
	}
	if err := json.Unmarshal(data, &pod); err != nil {
		t.Fatal(err)
	}
	s := pod.Spec
	if s.RuntimeClassName != "kata" || s.AutomountServiceAccountToken == nil || *s.AutomountServiceAccountToken || s.ActiveDeadlineSeconds != 3600+300 || s.RestartPolicy != "Never" {
		t.Errorf("isolamento e prazo: %+v", s)
	}
	near := s.Affinity.PodAffinity.Required
	if len(near) != 1 || near[0].TopologyKey != "kubernetes.io/hostname" || near[0].LabelSelector.MatchLabels["remote-agents.sandbox"] != "sbx-1" {
		t.Errorf("precisa ser no nó da sandbox: %+v", near)
	}
	c := s.Containers[0]
	if c.Image != "img" || c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation || c.Resources.Limits["memory"] != "2048Mi" {
		t.Errorf("container: %+v", c)
	}
	for _, m := range c.VolumeMounts {
		if m.MountPath == "/home" || m.MountPath == "/login" {
			t.Errorf("a home e o login não vão: %+v", m)
		}
	}
	if pod.Metadata.Labels["remote-agents.sandbox"] != "" || strings.Contains(string(data), "tok-secreto") {
		t.Errorf("rótulo de sandbox ou token à mostra: %s", data)
	}
	data, _ = json.Marshal(fake.objects["secrets/ra-wed-1"])
	if !strings.Contains(string(data), `"ownerReferences":[{"apiVersion":"v1","kind":"Pod","name":"ra-wed-1","uid":"uid-do-pod"}]`) {
		t.Errorf("o token vai num Secret, que sai com o pod: %s", data)
	}
	delete(fake.objects, "statefulsets/ra-wed-1")
	if err := k.StopWebEditor(ctx, "wed-1"); err != nil || fake.has("pods/ra-wed-1") || fake.has("secrets/ra-wed-1") {
		t.Errorf("sobrou algo: %v", err)
	}
	if err := k.StopWebEditor(ctx, "wed-1"); err != nil {
		t.Errorf("de novo: %v", err)
	}
	fake.failCall = "DELETE pods/ra-wed-1"
	if err := k.StopWebEditor(ctx, "wed-1"); err == nil {
		t.Error("quem encerra precisa saber que ele ficou")
	}
}

func TestKubernetesDizPorQueOEditorNaoSubiu(t *testing.T) {
	waiting := func(reason string) map[string]any {
		return map[string]any{"phase": "Pending", "containerStatuses": []any{map[string]any{"state": map[string]any{"waiting": map[string]any{"reason": reason}}}}}
	}
	for name, c := range map[string]struct {
		status map[string]any
		noRoom bool
		says   string
	}{
		"sem espaço": {map[string]any{"phase": "Pending", "conditions": []any{map[string]any{"type": "PodScheduled", "reason": "Unschedulable"}}}, true, ErrNoRoom.Error()},
		"imagem":     {waiting("ErrImageNeverPull"), false, "ErrImageNeverPull"},
		"parou":      {map[string]any{"phase": "Failed"}, false, "parou ao iniciar"},
	} {
		t.Run(name, func(t *testing.T) {
			k, fake := kubeEditor(t, c.status)
			k.noRoom = time.Millisecond
			err := k.StartWebEditor(context.Background(), webEditorSpec)
			if err == nil || !strings.Contains(err.Error(), c.says) || errors.Is(err, ErrNoRoom) != c.noRoom {
				t.Errorf("%v", err)
			}
			if fake.has("secrets/ra-wed-1") {
				t.Error("o token ficou para trás")
			}
		})
	}
	// O pod nasce antes do Secret, e o cluster pode reclamar por um instante.
	k, fake := kubeEditor(t, waiting("CreateContainerConfigError"))
	k.poll = time.Millisecond
	time.AfterFunc(50*time.Millisecond, func() {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if pod := fake.objects["pods/ra-wed-1"]; pod != nil {
			pod["status"] = map[string]any{"phase": "Running", "containerStatuses": []any{map[string]any{"ready": true}}}
		}
	})
	if err := k.StartWebEditor(context.Background(), webEditorSpec); err != nil {
		t.Errorf("o Secret chegou: %v", err)
	}
	k, _ = kubeEditor(t, waiting("CreateContainerConfigError"))
	k.noRoom = time.Millisecond
	if err := k.StartWebEditor(context.Background(), webEditorSpec); err == nil || !strings.Contains(err.Error(), "CreateContainerConfigError") {
		t.Errorf("o erro que fica: %v", err)
	}
	k, fake = setupKube(t)
	if err := k.StartWebEditor(context.Background(), webEditorSpec); !errors.Is(err, ErrNotFound) {
		t.Errorf("sem a sandbox: %v", err)
	}
	if _, err := k.Create(context.Background(), kubeSpec); err != nil {
		t.Fatal(err)
	}
	fake.failCall = "POST secrets"
	if err := k.StartWebEditor(context.Background(), webEditorSpec); err == nil {
		t.Error("sem o Secret, não há editor")
	}
}

func TestKubernetesListaOsEditores(t *testing.T) {
	k, fake := setupKube(t)
	pod := func(id, phase, reason string) {
		status := map[string]any{"phase": phase}
		if reason != "" {
			status["containerStatuses"] = []any{map[string]any{"state": map[string]any{"terminated": map[string]any{"reason": reason}}}}
		}
		fake.objects["pods/ra-"+id] = map[string]any{"status": status, "metadata": map[string]any{"labels": map[string]string{"remote-agents.web-editor": id, "remote-agents.web-editor-of": "sbx-1"}}}
	}
	pod("wed-1", "Running", "")
	pod("wed-2", "Failed", "OOMKilled")
	pod("wed-3", "Failed", "DeadlineExceeded")
	fake.objects["pods/outro"] = map[string]any{}
	got, err := k.WebEditors(context.Background())
	slices.SortFunc(got, func(a, b WebEditor) int { return strings.Compare(a.ID, b.ID) })
	want := []WebEditor{{ID: "wed-1", SandboxID: "sbx-1", Running: true}, {ID: "wed-2", SandboxID: "sbx-1", OutOfMemory: true}, {ID: "wed-3", SandboxID: "sbx-1"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v %v", got, err)
	}
	fake.failCall = "GET pods"
	if _, err := k.WebEditors(context.Background()); err == nil {
		t.Error("sem resposta do cluster, é um erro")
	}
}
