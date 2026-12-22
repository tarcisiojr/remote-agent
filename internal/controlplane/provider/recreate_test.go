package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func writes(calls []string) []string {
	return slices.DeleteFunc(slices.Clone(calls), func(c string) bool { return strings.HasPrefix(c, "GET ") })
}

// Se alguém trocar Recreate por Create, a cópia do blueprint cai em cima do
// trabalho da pessoa: estes testes falham.
func TestRecriarNaoEscreveNoWorkspace(t *testing.T) {
	ctx := context.Background()
	d, fake := setup(t)
	s := spec()
	s.TemplateVolume = "ra-tpl-api"
	ref, err := d.Recreate(ctx, s)
	if err != nil || ref != "c1" {
		t.Fatalf("Recreate = %q, %v", ref, err)
	}
	want := []string{"POST /volumes/create", "POST /volumes/create", "POST /containers/create", "POST /containers/c1/start"}
	if got := writes(fake.calls); !slices.Equal(got, want) {
		t.Errorf("só a home, o login e o container: %v", got)
	}
	if name := fake.bodies["POST /volumes/create"]["Name"]; name != "ra-home-u1" {
		t.Errorf("último volume criado: %v", name)
	}
	mounts := fake.bodies["POST /containers/create"]["HostConfig"].(map[string]any)["Mounts"].([]any)
	if m := mounts[0].(map[string]any); m["Source"] != "ra-ws-sbx-abc" || m["Target"] != "/home/dev/workspace" {
		t.Errorf("mounts: %v", mounts)
	}

	k, kube := setupKube(t)
	ks := kubeSpec
	ks.TemplateVolume = "ra-tpl-api"
	if _, err := k.Create(ctx, kubeSpec); err != nil {
		t.Fatal(err)
	}
	delete(kube.objects, "statefulsets/ra-sbx-1") // o Secret fica, com o token antigo
	kube.sync()
	kube.calls = nil
	ks.Env = map[string]string{"AGENTD_TOKEN": "tok-novo"}
	if ref, err := k.Recreate(ctx, ks); err != nil || ref != "ra-sbx-1" {
		t.Fatalf("Recreate = %q, %v", ref, err)
	}
	for _, call := range kube.calls {
		if strings.HasPrefix(call, "POST pods") || strings.Contains(call, "ra-tpl-api") {
			t.Errorf("copiou o blueprint: %v", kube.calls)
		}
	}
	if raw, _ := json.Marshal(kube.objects["secrets/ra-sbx-1"]); !strings.Contains(string(raw), "tok-novo") {
		t.Errorf("o Secret deveria ter os valores de agora: %s", raw)
	}
}

func TestRecriarSemOWorkspaceNaoCriaNada(t *testing.T) {
	ctx := context.Background()
	d, fake := setup(t)
	fake.lost["ra-ws-sbx-abc"] = true
	if _, err := d.Recreate(ctx, spec()); !errors.Is(err, ErrVolumeMissing) || len(writes(fake.calls)) != 0 {
		t.Errorf("Docker: %v %v", err, fake.calls)
	}
	k, kube := setupKube(t)
	if _, err := k.Recreate(ctx, kubeSpec); !errors.Is(err, ErrVolumeMissing) || len(writes(kube.calls)) != 0 {
		t.Errorf("Kubernetes: %v %v", err, kube.calls)
	}
}

func TestRecriarComONomeOcupado(t *testing.T) {
	ctx := context.Background()
	container := func(instance, sandbox string) map[string]any {
		labels := map[string]string{"remote-agents.sandbox": sandbox}
		if instance != "" {
			labels["remote-agents.instance"] = instance
		}
		return map[string]any{"Id": "c9", "Config": map[string]any{"Labels": labels}}
	}
	for name, tt := range map[string]struct {
		found map[string]any
		ours  bool
	}{
		"desta sandbox":    {container("a", "sbx-abc"), true},
		"de outra":         {container("a", "sbx-xyz"), false},
		"de outra, igual":  {container("b", "sbx-abc"), false},
		"sem instância":    {container("", "sbx-abc"), false},
		"sem rótulo algum": {map[string]any{"Id": "c9"}, false},
	} {
		d, fake := setup(t)
		d.Instance = "a"
		fake.named["ra-sbx-abc"] = tt.found
		ref, err := d.Recreate(ctx, spec())
		if tt.ours && (err != nil || ref != "c9" || !fake.has("POST /containers/c9/start") || fake.has("POST /containers/create")) {
			t.Errorf("%s: deveria ser adotado: %q %v %v", name, ref, err, fake.calls)
		}
		if !tt.ours && (!errors.Is(err, ErrNameTaken) || len(writes(fake.calls)) != 0) {
			t.Errorf("%s: deveria recusar sem tocar: %v %v", name, err, fake.calls)
		}
	}

	k, kube := setupKube(t)
	if _, err := k.Create(ctx, kubeSpec); err != nil {
		t.Fatal(err)
	}
	if ref, err := k.Recreate(ctx, kubeSpec); err != nil || ref != "ra-sbx-1" {
		t.Errorf("a que já foi refeita é usada: %q %v", ref, err)
	}
	kube.objects["statefulsets/ra-sbx-1"]["metadata"].(map[string]any)["labels"] = map[string]any{}
	kube.calls = nil
	if _, err := k.Recreate(ctx, kubeSpec); !errors.Is(err, ErrNameTaken) || len(writes(kube.calls)) != 0 {
		t.Errorf("a alheia fica como está: %v %v", err, kube.calls)
	}
}

func TestRecriarPropagaAsFalhas(t *testing.T) {
	ctx := context.Background()
	for _, path := range []string{"GET /volumes/", "GET /containers/ra-", "POST /volumes/create", "POST /containers/create", "POST /containers/c1/start"} {
		d, fake := setup(t)
		fake.failPath = path
		if _, err := d.Recreate(ctx, spec()); err == nil || !strings.Contains(err.Error(), "falha simulada") {
			t.Errorf("%s: %v", path, err)
		}
	}
	withDocker := spec()
	withDocker.Docker = true
	d, _ := setup(t)
	if _, err := d.Recreate(ctx, withDocker); !errors.Is(err, ErrDockerUnavailable) {
		t.Errorf("Docker na sandbox: %v", err)
	}

	setupLost := func() (*Kubernetes, *fakeKube) {
		k, kube := setupKube(t)
		if _, err := k.Create(ctx, kubeSpec); err != nil {
			t.Fatal(err)
		}
		delete(kube.objects, "statefulsets/ra-sbx-1")
		return k, kube
	}
	for _, call := range []string{"GET persistentvolumeclaims", "GET statefulsets", "DELETE secrets", "POST secrets", "POST statefulsets"} {
		k, kube := setupLost()
		kube.failCall = call
		if _, err := k.Recreate(ctx, kubeSpec); err == nil || !strings.Contains(err.Error(), "falha simulada") {
			t.Errorf("%s: %v", call, err)
		}
	}
	k, kube := setupLost()
	k.lookup = func(context.Context, string, string) ([]netip.Addr, error) { return nil, nil }
	kube.calls = nil
	// Um nome sem endereço não é uma sandbox que não existe.
	if _, err := k.Recreate(ctx, kubeSpec); err == nil || errors.Is(err, ErrNotFound) || len(writes(kube.calls)) != 0 {
		t.Errorf("sem os endereços: %v %v", err, kube.calls)
	}
	ks := kubeSpec
	ks.Docker = true
	if _, err := k.Recreate(ctx, ks); !errors.Is(err, ErrDockerUnavailable) {
		t.Errorf("Docker sem a imagem dele: %v", err)
	}
}

func TestParadaRemovidaOuForaDoAr(t *testing.T) {
	ctx := context.Background()
	d, fake := setup(t)
	k, kube := setupKube(t)
	dRef, err := d.Create(ctx, spec())
	kRef, kErr := k.Create(ctx, kubeSpec)
	if err := errors.Join(err, kErr); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		p      Provider
		ref    string
		remove func()
		breaks func()
	}{
		"docker":     {d, dRef, func() { fake.missingID = dRef }, func() { fake.failPath = "GET " }},
		"kubernetes": {k, kRef, func() { delete(kube.objects, "statefulsets/"+kRef) }, func() { kube.failCall = "GET " }},
	} {
		if stopped, err := tt.p.Stopped(ctx, tt.ref); err != nil || stopped {
			t.Errorf("%s, rodando: %v %v", name, stopped, err)
		}
		if err := tt.p.Stop(ctx, tt.ref); err != nil {
			t.Fatal(err)
		}
		if stopped, err := tt.p.Stopped(ctx, tt.ref); err != nil || !stopped {
			t.Errorf("%s, parada: %v %v", name, stopped, err)
		}
		tt.remove()
		if _, err := tt.p.Stopped(ctx, tt.ref); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s, removida: %v", name, err)
		}
		tt.breaks()
		if _, err := tt.p.Stopped(ctx, tt.ref); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s, fora do ar: %v", name, err)
		}
		if _, err := tt.p.VolumeExists(ctx, "ra-ws"); err == nil {
			t.Errorf("%s: sem resposta não se sabe do volume", name)
		}
	}
}

// Um pod que o cluster está repondo não é uma sandbox desligada.
func TestKubernetesPodForaDoArNaoEhParada(t *testing.T) {
	ctx := context.Background()
	k, kube := setupKube(t)
	ref, err := k.Create(ctx, kubeSpec)
	if err != nil {
		t.Fatal(err)
	}
	kube.objects["statefulsets/"+ref]["status"] = map[string]any{"readyReplicas": 0.0}
	delete(kube.objects, "pods/"+ref+"-0")
	if stopped, err := k.Stopped(ctx, ref); err != nil || stopped {
		t.Fatalf("Stopped = %v, %v", stopped, err)
	}
}
