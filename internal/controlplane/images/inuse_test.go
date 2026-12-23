package images_test

import (
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

const (
	oldImage = "remote-agents/blueprint-antigo:1-aaaa"
	twin     = "remote-agents/blueprint-gemeo:1-bbbb"
)

func (e *env) exists(t *testing.T, image string) bool {
	t.Helper()
	_, err := e.prov.ResolveImage(t.Context(), image)
	if err != nil && !errors.Is(err, provider.ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

// Tudo que ainda depende de uma imagem a segura, pelo nome ou só pelo conteúdo.
func TestOQueSeguraUmaImagem(t *testing.T) {
	digest := cptest.DigestOf("conteúdo")
	sandbox := func(sb cp.Sandbox) func(*env) error {
		sb.ID, sb.Blueprint, sb.ImageDigest = "sbx-segura", "linux-claude", digest
		return func(e *env) error {
			sb.OwnerID = e.Ana.ID
			return e.Store.CreateSandbox(t.Context(), sb, cp.Quota{})
		}
	}
	version := func(image, dig, status string) func(*env) error {
		return func(e *env) error {
			return e.Store.CreateBlueprintVersion(t.Context(), cp.BlueprintVersion{BlueprintID: "linux-claude", Version: 7, Devcontainer: file, Dockerfile: "FROM img:dev", Image: image, Status: status, Proof: cp.ImageProof{Digest: dig}})
		}
	}
	saved := func(image, dig string) func(*env) error {
		return func(e *env) error {
			return e.Store.CreateBlueprint(t.Context(), cp.Blueprint{ID: "bp-salvo", Name: "Salvo", Image: image, CreatedBy: e.Ana.ID, Source: cp.BlueprintSnapshot, Proof: cp.ImageProof{Digest: dig}})
		}
	}
	agent := func(image, dig string) func(*env) error {
		return func(e *env) error {
			return e.Store.SaveCustomAgent(t.Context(), cp.Agent{ID: "acme", Custom: true, Image: image, Proof: cp.ImageProof{Digest: dig}})
		}
	}
	for name, hold := range map[string]func(*env) error{
		"sandbox ligada":                 sandbox(cp.Sandbox{State: cp.StateRunning}),
		"sandbox suspensa":               sandbox(cp.Sandbox{State: cp.StateSuspended}),
		"reserva":                        sandbox(cp.Sandbox{State: cp.StateRunning, Pool: "trg-1"}),
		"reserva suspensa":               sandbox(cp.Sandbox{State: cp.StateSuspended, Pool: "trg-1"}),
		"versão em vigor, pelo nome":     version(oldImage, "", cp.VersionReady),
		"versão em vigor, pelo digest":   version(twin, digest, cp.VersionReady),
		"versão sem digest guardado":     version(twin, "", cp.VersionReady),
		"versão em construção":           version(oldImage, "", cp.VersionBuilding),
		"versão à espera da verificação": version(twin, digest, cp.VersionScanning),
		"versão impedida":                version(twin, digest, cp.VersionBlocked),
		"versão em teste":                version(twin, digest, cp.VersionTesting),
		"blueprint salvo, pelo nome":     saved("registry.example.com:5000/"+oldImage, ""),
		"blueprint salvo, pelo digest":   saved(twin, digest),
		"agente, pelo digest":            agent("remote-agents/agent-acme:1", digest),
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			e.prov.Push(oldImage, digest)
			e.prov.Push(twin, digest)
			if err := hold(e); err != nil {
				t.Fatal(err)
			}
			if err := e.Images.Discard(t.Context(), []string{oldImage})[0]; !errors.Is(err, provider.ErrInUse) || !e.exists(t, oldImage) {
				t.Fatalf("a imagem está em uso: %v", err)
			}
		})
	}
	for name, idle := range map[string]func(*env) error{
		"nada":                      func(*env) error { return nil },
		"versão que falhou":         version(oldImage, digest, cp.VersionFailed),
		"versão reprovada no teste": version(oldImage, digest, cp.VersionRejected),
		"outra imagem":              version(twin, cptest.DigestOf("outro"), cp.VersionReady),
		"versão antiga, já substituída por outra": func(e *env) error {
			next := cp.BlueprintVersion{BlueprintID: "linux-claude", Version: 8, Devcontainer: file, Image: "img:dev", Status: cp.VersionReady}
			return errors.Join(version(oldImage, digest, cp.VersionReady)(e), e.Store.CreateBlueprintVersion(t.Context(), next))
		},
	} {
		t.Run("não segura: "+name, func(t *testing.T) {
			e := setup(t)
			e.prov.Push(oldImage, digest)
			e.prov.Push(twin, cptest.DigestOf("outro"))
			if err := idle(e); err != nil {
				t.Fatal(err)
			}
			if err := e.Images.Discard(t.Context(), []string{oldImage})[0]; err != nil || e.exists(t, oldImage) {
				t.Fatalf("ninguém usa a imagem: %v", err)
			}
		})
	}
}

// A imagem nova de um agente só entra no banco quando a instalação termina.
func TestInstalacaoEmCursoSeguraAsImagensDoAgente(t *testing.T) {
	e := setup(t)
	image := "remote-agents/agent-acme:nova"
	e.prov.Push(image, cptest.DigestOf(image))
	for _, c := range []struct {
		build string
		held  bool
	}{{cp.AgentBuilding, true}, {cp.AgentReady, false}} {
		if err := e.Store.SaveCustomAgent(t.Context(), cp.Agent{ID: "acme", Custom: true, Build: c.build}); err != nil {
			t.Fatal(err)
		}
		if err := e.Images.Discard(t.Context(), []string{image})[0]; errors.Is(err, provider.ErrInUse) != c.held || e.exists(t, image) != c.held {
			t.Fatalf("%s: %v", c.build, err)
		}
	}
}

// Sem saber o que está em uso, nada é apagado.
func TestLeituraQueFalhaNaoApagaNada(t *testing.T) {
	e := setup(t)
	e.prov.Push(oldImage, cptest.DigestOf("conteúdo"))
	for _, method := range []string{"ListBlueprints", "ReadyBlueprintVersions", "ImageVersions", "CustomAgents", "ListSandboxes"} {
		e.db.Fail(method)
		for i, err := range e.Images.Discard(t.Context(), []string{oldImage, twin}) {
			if !errors.Is(err, storetest.ErrInjected) || !e.exists(t, oldImage) {
				t.Errorf("%s, imagem %d: %v", method, i, err)
			}
		}
	}
	e.db.Fail()
	e.build(t, "linux-claude")
	e.Prov.Fail["resolve"] = errors.New("registry fora")
	err := e.Images.Discard(t.Context(), []string{oldImage})[0]
	delete(e.Prov.Fail, "resolve")
	if err == nil || !e.exists(t, oldImage) {
		t.Fatalf("sem o digest da versão em vigor: %v", err)
	}
	if err := e.Images.Discard(t.Context(), []string{oldImage, "remote-agents/blueprint-x:1"}); err[0] != nil || err[1] != nil || e.exists(t, oldImage) {
		t.Fatalf("a que não existe conta como apagada: %v", err)
	}
}

// Uma sandbox suspensa volta com a imagem com que nasceu, mesmo depois de outra versão
// entrar em vigor.
func TestVersaoNovaNaoTiraAImagemDaSuspensa(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	first := e.build(t, "linux-claude")
	sb, err := e.Svc.CreateSandbox(ctx, e.Admin, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
	if _, err := e.Svc.Suspend(ctx, e.Admin, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateSuspended)
	e.build(t, "linux-claude")
	if !e.exists(t, first.Image) {
		t.Fatal("a sandbox suspensa perdeu a imagem")
	}
	if err := e.Svc.Delete(ctx, e.Admin, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if err := e.Images.Discard(ctx, []string{first.Image})[0]; err != nil || e.exists(t, first.Image) {
		t.Fatalf("sem a sandbox, ela sai: %v", err)
	}
}
