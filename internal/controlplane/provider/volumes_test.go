package provider

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// O Docker cria, vazio, o volume que falta: nenhuma cópia pode partir dele.
func TestCopiarOVolumeQueSumiuNaoOCriaVazio(t *testing.T) {
	ctx := context.Background()
	fromTemplate := spec()
	fromTemplate.TemplateVolume = "origem"
	for name, op := range map[string]func(p Provider) error{
		"salvar como blueprint": func(p Provider) error { return p.SnapshotVolume(ctx, "img", "origem", "destino") },
		"copiar":                func(p Provider) error { return p.CopyVolume(ctx, "img", "origem", "destino") },
		"criar a partir dele":   func(p Provider) error { _, err := p.Create(ctx, fromTemplate); return err },
	} {
		d, fake := setup(t)
		fake.lost["origem"], fake.lost["destino"] = true, true
		if err := op(d); !errors.Is(err, ErrVolumeMissing) || !fake.lost["origem"] || !fake.lost["destino"] {
			t.Errorf("%s: %v %v", name, err, fake.calls)
		}
		if fake.has("POST /containers/create") {
			t.Errorf("%s: nenhum container deveria nascer: %v", name, fake.calls)
		}

		// Some entre a pergunta e a criação do auxiliar.
		d, fake = setup(t)
		fake.had("origem", "sbx-abc")
		fake.beforeCreate = func() { fake.lost["origem"] = true }
		if err := op(d); !errors.Is(err, ErrVolumeMissing) || !fake.lost["origem"] {
			t.Errorf("%s, no meio: %v %v", name, err, fake.calls)
		}
		if fake.has("POST /containers/c1/start") || !fake.has("DELETE /containers/c1") {
			t.Errorf("%s, no meio: o auxiliar não pode rodar: %v", name, fake.calls)
		}
	}
	k, _ := setupKube(t)
	if err := k.SnapshotVolume(ctx, "img", "origem", "destino"); !errors.Is(err, ErrVolumeMissing) {
		t.Errorf("Kubernetes: %v", err)
	}
}

func TestOWorkspaceQueSomeAntesDeRecriarNaoVoltaVazio(t *testing.T) {
	ctx := context.Background()
	const ws = "ra-ws-sbx-abc"
	d, fake := setup(t)
	fake.had(ws, "sbx-abc")
	fake.beforeCreate = func() { fake.lost[ws] = true }
	if ref, err := d.Recreate(ctx, spec()); !errors.Is(err, ErrVolumeMissing) || ref != "" {
		t.Fatalf("Recreate = %q, %v", ref, err)
	}
	if fake.has("POST /containers/c1/start") {
		t.Error("ligou sobre um volume vazio")
	}
	deleted := slices.DeleteFunc(slices.Clone(fake.calls), func(c string) bool { return !strings.HasPrefix(c, "DELETE ") })
	if !slices.Equal(deleted, []string{"DELETE /containers/c1", "DELETE /volumes/" + ws}) {
		t.Errorf("só o que nasceu agora é apagado: %v", deleted)
	}

	// Alguém restaurou o volume, com rótulos, no mesmo instante: não é nosso.
	d, fake = setup(t)
	fake.beforeCreate = func() {
		fake.lost[ws] = true
		fake.bear(ws, map[string]string{"remote-agents.sandbox": "sbx-abc"})
	}
	if _, err := d.Recreate(ctx, spec()); !errors.Is(err, ErrVolumeDoubt) || fake.has("DELETE /volumes/"+ws) {
		t.Errorf("o volume restaurado não pode ser apagado: %v %v", err, fake.calls)
	}
}

func TestVolumeAntigoSemRotuloContinuaValendo(t *testing.T) {
	d, fake := setup(t) // no servidor simulado, os que já existem não têm rótulos
	if _, err := d.Recreate(context.Background(), spec()); err != nil {
		t.Fatal(err)
	}
	for _, c := range fake.calls {
		if strings.HasPrefix(c, "DELETE ") {
			t.Errorf("nada deveria ser apagado: %v", fake.calls)
		}
	}
}

func TestSemConferirOVolumeOContainerNaoLiga(t *testing.T) {
	d, fake := setup(t)
	fake.beforeCreate = func() { fake.failPath = "GET /volumes/" }
	if _, err := d.Recreate(context.Background(), spec()); err == nil || errors.Is(err, ErrVolumeMissing) {
		t.Fatalf("a falha deveria aparecer: %v", err)
	}
	if fake.has("POST /containers/c1/start") || !fake.has("DELETE /containers/c1") || fake.has("DELETE /volumes/ra-ws-sbx-abc") {
		t.Errorf("sem saber, desfaz só o container: %v", fake.calls)
	}

	d, fake = setup(t)
	fake.beforeCreate = func() { fake.lost["ra-ws-sbx-abc"], fake.failPath = true, "DELETE /" }
	if _, err := d.Recreate(context.Background(), spec()); err == nil || !strings.Contains(err.Error(), "falha simulada") {
		t.Errorf("o que ficou para trás precisa aparecer: %v", err)
	}
}

func TestAcharPeloNome(t *testing.T) {
	ctx := context.Background()
	d, fake := setup(t)
	d.Instance = "a"
	if _, err := d.Find(ctx, "sbx-abc"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Docker, nenhum: %v", err)
	}
	fake.named["ra-sbx-abc"] = map[string]any{"Id": "c9", "Config": map[string]any{"Labels": map[string]string{"remote-agents.sandbox": "sbx-abc", "remote-agents.instance": "a"}}}
	if ref, err := d.Find(ctx, "sbx-abc"); err != nil || ref != "c9" {
		t.Errorf("Docker: %q %v", ref, err)
	}
	k, _ := setupKube(t)
	if _, err := k.Find(ctx, "sbx-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Kubernetes, nenhum: %v", err)
	}
	if _, err := k.Create(ctx, kubeSpec); err != nil {
		t.Fatal(err)
	}
	if ref, err := k.Find(ctx, "sbx-1"); err != nil || ref != "ra-sbx-1" {
		t.Errorf("Kubernetes: %q %v", ref, err)
	}
}

// Um PVC em remoção some assim que ninguém mais o usa.
func TestKubernetesPVCEmRemocaoNaoServe(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{kubeSpec.WorkspaceVolume, kubeSpec.HomeVolume} {
		k, kube := setupKube(t)
		if _, err := k.Create(ctx, kubeSpec); err != nil {
			t.Fatal(err)
		}
		delete(kube.objects, "statefulsets/ra-sbx-1")
		kube.objects["persistentvolumeclaims/"+name]["metadata"].(map[string]any)["deletionTimestamp"] = "2026-01-02T03:04:05Z"
		if _, err := k.VolumeExists(ctx, name); !errors.Is(err, ErrRemoving) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := k.Recreate(ctx, kubeSpec); !errors.Is(err, ErrRemoving) || kube.has("statefulsets/ra-sbx-1") {
			t.Errorf("recriou sobre %s, que vai sumir: %v", name, err)
		}
		if err := k.CopyVolume(ctx, "img", name, "destino"); !errors.Is(err, ErrRemoving) {
			t.Errorf("copiou %s: %v", name, err)
		}
	}
}

func TestKubernetesComOStatefulSetNoLugarRefazAHome(t *testing.T) {
	ctx := context.Background()
	k, kube := setupKube(t)
	if _, err := k.Create(ctx, kubeSpec); err != nil {
		t.Fatal(err)
	}
	home := "persistentvolumeclaims/" + kubeSpec.HomeVolume
	delete(kube.objects, home)
	if _, err := k.Recreate(ctx, kubeSpec); err != nil || !kube.has(home) {
		t.Fatalf("Recreate: %v, home %v", err, kube.has(home))
	}
	delete(kube.objects, home)
	kube.failCall = "POST persistentvolumeclaims"
	if ref, err := k.Recreate(ctx, kubeSpec); err == nil || ref != "ra-sbx-1" {
		t.Errorf("a falha deveria aparecer, com a referência: %q %v", ref, err)
	}
}

func TestKubernetesPodEmEncerramentoNaoEstaPronto(t *testing.T) {
	k, kube := setupKube(t)
	k.cfg.StartTimeout = 50 * time.Millisecond
	kube.leaving = true
	if _, err := k.Create(context.Background(), kubeSpec); err == nil {
		t.Error("o pod que está saindo não é o da sandbox ligada")
	}
}

// Sem rótulos antes, um volume que parece outro pode ser o restaurado à mão.
func TestVolumeSemRotuloQueMudaNaoEhApagado(t *testing.T) {
	const ws = "ra-ws-sbx-abc"
	d, fake := setup(t)
	fake.beforeCreate = func() { fake.born[ws] = map[string]any{"CreatedAt": "outra hora"} }
	ref, err := d.Recreate(context.Background(), spec())
	if !errors.Is(err, ErrVolumeDoubt) || errors.Is(err, ErrVolumeMissing) || ref != "" {
		t.Errorf("deveria pedir a conferência: %q %v", ref, err)
	}
	if fake.has("DELETE /volumes/"+ws) || !fake.has("DELETE /containers/c1") || fake.has("POST /containers/c1/start") {
		t.Errorf("só o container é desfeito: %v", fake.calls)
	}
}

func TestContainerQueSobrouSemLigar(t *testing.T) {
	ctx := context.Background()
	const ws = "ra-ws-sbx-abc"
	// O volume some, o container nasce com outro, vazio, e não dá para desfazer.
	d, fake := setup(t)
	fake.had(ws, "sbx-abc")
	fake.beforeCreate = func() { fake.lost[ws], fake.failPath = true, "DELETE /" }
	if _, err := d.Recreate(ctx, spec()); !errors.Is(err, ErrVolumeMissing) || !strings.Contains(err.Error(), "falha simulada") {
		t.Fatalf("Recreate: %v", err)
	}
	fake.failPath = ""
	ref, err := d.Find(ctx, "sbx-abc")
	if err != nil {
		t.Fatal(err)
	}
	for name, start := range map[string]func() error{
		"recriar de novo":            func() error { _, err := d.Recreate(ctx, spec()); return err },
		"ligar pela referência dele": func() error { return d.Start(ctx, ref, Size{MemoryMB: 1024, CPUs: 1}) },
	} {
		if err := start(); !errors.Is(err, ErrVolumeMissing) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if fake.running[ref] || fake.has("DELETE /volumes/"+ws) {
		t.Errorf("nem ligar sobre o vazio, nem apagar: %v", fake.calls)
	}

	// De uma versão que montava o workspace em Binds e não marcava o vazio.
	d, fake = setup(t)
	fake.containers["c9"] = map[string]any{"Labels": map[string]string{"remote-agents.sandbox": "sbx-abc"}, "HostConfig": map[string]any{"Binds": []string{ws + ":/w"}}}
	if err := d.Start(ctx, "c9", Size{}); !errors.Is(err, ErrVolumeDoubt) || !strings.Contains(err.Error(), "ra-sbx-abc") || fake.running["c9"] {
		t.Errorf("container antigo, volume sem rótulo: %v", err)
	}
	fake.had(ws, "sbx-abc")
	if err := d.Start(ctx, "c9", Size{}); err != nil || !fake.running["c9"] {
		t.Errorf("container antigo, volume no lugar: %v", err)
	}

	// A plataforma parou entre criar e ligar, com o workspace no lugar.
	d, fake = setup(t)
	fake.had(ws, "sbx-abc")
	fake.failPath = "POST /containers/c1/start"
	if ref, err = d.Recreate(ctx, spec()); err == nil || ref != "c1" {
		t.Fatalf("Recreate = %q, %v", ref, err)
	}
	fake.failPath = ""
	if ref, err = d.Recreate(ctx, spec()); err != nil || ref != "c1" || !fake.running["c1"] {
		t.Errorf("o container legítimo deveria ser aproveitado: %q %v", ref, err)
	}
}

// Entre desfazer o container e apagar o volume que nasceu com ele, a plataforma
// pode cair ou o Docker falhar: o volume vazio não pode passar pelo original.
func TestOVolumeVazioQueSobrouNaoPassaPeloOriginal(t *testing.T) {
	ctx := context.Background()
	const ws = "ra-ws-sbx-abc"
	for name, tt := range map[string]struct {
		labeled bool   // o original tinha os rótulos da plataforma
		fail    string // o que não deu para desfazer
	}{
		"só o volume ficou":                 {true, "DELETE /volumes/"},
		"o original não tinha rótulos":      {false, "DELETE /volumes/"},
		"o container foi apagado por fora":  {true, "DELETE /"},
		"sem rótulos, e o container também": {false, "DELETE /"},
	} {
		t.Run(name, func(t *testing.T) {
			d, fake := setup(t)
			if tt.labeled {
				fake.had(ws, "sbx-abc")
			}
			fake.beforeCreate = func() { fake.lost[ws], fake.failPath = true, tt.fail }
			if _, err := d.Recreate(ctx, spec()); err == nil {
				t.Fatal("o workspace sumiu no meio")
			}
			fake.beforeCreate, fake.failPath = nil, ""
			clear(fake.containers)
			for range 2 {
				if _, err := d.Recreate(ctx, spec()); !errors.Is(err, ErrVolumeMissing) {
					t.Fatalf("aceitou o volume vazio: %v", err)
				}
			}
			if found, err := d.VolumeExists(ctx, ws); !errors.Is(err, ErrVolumeReplaced) || found {
				t.Errorf("o workspace não existe mais: %v %v", found, err)
			}
			if err := d.CopyVolume(ctx, "img", ws, "destino"); !errors.Is(err, ErrVolumeMissing) {
				t.Errorf("copiou o volume vazio: %v", err)
			}
			if len(fake.running) != 0 {
				t.Errorf("nada pode ligar: %v", fake.calls)
			}
		})
	}
}
