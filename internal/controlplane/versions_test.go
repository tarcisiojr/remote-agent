package controlplane_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

// fakeBuilder é um provider que também constrói imagens.
type fakeBuilder struct {
	*fakeProvider
	build func(req provider.BuildRequest, log io.Writer) error
}

func (f *fakeBuilder) BuildImage(_ context.Context, req provider.BuildRequest, log io.Writer) error {
	return f.build(req, log)
}

func (f *fakeBuilder) RemoveImage(_ context.Context, tag string) error { return f.record("rmi " + tag) }

// withBuilder troca o serviço por um que constrói imagens, com falhas no banco sob demanda.
func withBuilder(e env, build func(provider.BuildRequest, io.Writer) error) (env, *storetest.Faulty) {
	db := storetest.NewFaulty(e.store)
	e.svc = cp.NewService(cp.Config{
		AgentKey: key, SandboxImage: "img:dev", Network: "sbx-net", EgressProxy: "http://egress:3128", MaxPerUser: 5,
	}, db, &fakeBuilder{e.prov, build}, nil, nil, builtin, quietLog())
	return e, db
}

const withDockerfile = `{"name": "Com jq", "build": {"dockerfile": "Dockerfile"}, "hostRequirements": {"memory": "4gb"}}`

func TestEditarBlueprintComImagemPronta(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nil, nil)
	d, err := e.svc.BlueprintDetail(ctx, e.ana, "linux-claude")
	if err != nil || d.Editable || d.CanBuild || d.LatestVersion != 0 || !strings.Contains(d.Devcontainer, `"agent": "claude"`) {
		t.Fatalf("original: %+v %v", d, err)
	}
	edit := cp.UpdateBlueprintRequest{Devcontainer: `{"name": "Novo nome", "postStartCommand": "npm ci", "forwardPorts": [1],
		"customizations": {"remote-agents": {"instructions": "Leia o README."}}}`}
	if _, _, err := e.svc.UpdateBlueprint(ctx, e.ana, "linux-claude", edit); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("o catálogo é de quem administra: %v", err)
	}
	v, warnings, err := e.svc.UpdateBlueprint(ctx, e.admin, "linux-claude", edit)
	if err != nil || v.Version != 1 || v.Status != cp.VersionReady || len(warnings) != 1 {
		t.Fatalf("editar: %+v %v %v", v, warnings, err)
	}
	if _, _, err := e.svc.UpdateBlueprint(ctx, e.admin, "linux-claude", edit); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("edição sobre versão antiga: %v", err)
	}
	sandboxRodando(t, e)
	got := e.prov.specs[0]
	if got.Env["AGENTD_SETUP"] != "npm ci" || !strings.HasSuffix(got.Env["AGENTD_CONTEXT"], "Leia o README.") ||
		got.Env["AGENTD_SESSION_INIT"] != "claude" || got.Image != "img:dev" || got.HelperImage != "img:dev" {
		t.Fatalf("sandbox nova: %+v", got)
	}
	if err := e.svc.RestoreBlueprint(ctx, e.ana, "linux-claude"); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("restaurar sem permissão: %v", err)
	}
	if err := e.svc.RestoreBlueprint(ctx, e.admin, "linux-claude"); err != nil {
		t.Fatal(err)
	}
	if d, _ := e.svc.BlueprintDetail(ctx, e.admin, "linux-claude"); d.Name != "Linux + Claude Code" || !d.Editable || len(d.Versions) != 0 {
		t.Fatalf("restaurado: %+v", d)
	}
	edit.Devcontainer, edit.Dockerfile = withDockerfile, "FROM img:dev"
	if _, _, err := e.svc.UpdateBlueprint(ctx, e.admin, "linux-claude", edit); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("provider que não constrói: %v", err)
	}
}

func TestConstruirAImagemDoBlueprint(t *testing.T) {
	ctx := context.Background()
	started, finish := make(chan provider.BuildRequest), make(chan error)
	e, _ := withBuilder(setup(t, nil, nil), func(req provider.BuildRequest, log io.Writer) error {
		_, _ = log.Write([]byte("\x1b[91mpasso 1\x1b[0m\r\n" + strings.Repeat("x", 70<<10) + "fim\n"))
		started <- req
		return <-finish
	})
	copia, err := e.svc.DuplicateBlueprint(ctx, e.ana, "linux-claude")
	if err != nil || copia.Name != "Linux + Claude Code (cópia)" || copia.CreatedBy != e.ana.ID {
		t.Fatalf("duplicar: %+v %v", copia, err)
	}
	edit := cp.UpdateBlueprintRequest{Devcontainer: withDockerfile, Dockerfile: "FROM img:dev\nUSER root\nRUN apt-get install -y jq\nUSER dev\n"}
	if v, _, err := e.svc.UpdateBlueprint(ctx, e.ana, copia.ID, edit); err != nil || v.Status != cp.VersionBuilding {
		t.Fatalf("editar: %+v %v", v, err)
	}
	req := <-started
	if req.Network != "sbx-net" || req.Proxy != "http://egress:3128" || req.Dockerfile != edit.Dockerfile {
		t.Fatalf("build: %+v", req)
	}
	d, _ := e.svc.BlueprintDetail(ctx, e.ana, copia.ID)
	if !d.CanBuild || d.Version != 0 || d.LatestVersion != 1 || d.Versions[0].Status != cp.VersionBuilding || !strings.HasSuffix(d.Versions[0].Log, "fim\n") {
		t.Fatalf("durante o build vale a original: %+v", d.Blueprint)
	}
	edit.BaseVersion = 1
	if _, _, err := e.svc.UpdateBlueprint(ctx, e.ana, copia.ID, edit); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("editar durante o build: %v", err)
	}
	if err := e.svc.RestoreBlueprint(ctx, e.ana, copia.ID); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("restaurar durante o build: %v", err)
	}
	finish <- nil
	e.svc.Wait()
	d, _ = e.svc.BlueprintDetail(ctx, e.bia, copia.ID)
	if d.Version != 1 || d.Name != "Com jq" || d.MemoryMB != 4096 || d.Image != req.Tag || d.Editable {
		t.Fatalf("pronta: %+v", d.Blueprint)
	}

	// Uma falha aparece no log e não afeta a versão em vigor.
	if _, _, err := e.svc.UpdateBlueprint(ctx, e.ana, copia.ID, edit); err != nil {
		t.Fatal(err)
	}
	if second := <-started; second.Tag == req.Tag {
		t.Fatal("cada versão tem a própria imagem")
	}
	finish <- errors.New("apt falhou")
	e.svc.Wait()
	d, _ = e.svc.BlueprintDetail(ctx, e.ana, copia.ID)
	if d.Version != 1 || d.LatestVersion != 2 || d.Versions[0].Status != cp.VersionFailed || !strings.Contains(d.Versions[0].Log, "Erro: apt falhou") || d.Versions[1].Log != "" {
		t.Fatalf("falha: %+v", d.Versions[0].Status)
	}
	if err := e.svc.DeleteBlueprint(ctx, e.ana, copia.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.store.ListBlueprintVersions(ctx, copia.ID); len(list) != 0 {
		t.Fatalf("versões sem blueprint: %+v", list)
	}
}

func TestImagensSemUsoSaoApagadas(t *testing.T) {
	ctx := context.Background()
	e, db := withBuilder(setup(t, nil, nil), func(provider.BuildRequest, io.Writer) error { return nil })
	copia, _ := e.svc.DuplicateBlueprint(ctx, e.ana, "linux-claude")
	save := func(base int) string {
		t.Helper()
		v, _, err := e.svc.UpdateBlueprint(ctx, e.ana, copia.ID, cp.UpdateBlueprintRequest{Devcontainer: withDockerfile, Dockerfile: "FROM img:dev", BaseVersion: base})
		if err != nil {
			t.Fatal(err)
		}
		e.svc.Wait()
		return "rmi " + v.Image
	}
	removed := func(call string) bool { return strings.Contains(strings.Join(e.prov.calls, "|"), call) }
	first := save(0)
	if removed("rmi") {
		t.Fatalf("a imagem em vigor fica: %v", e.prov.calls)
	}
	derivada, err := e.svc.DuplicateBlueprint(ctx, e.bia, copia.ID) // usa a primeira imagem
	if err != nil {
		t.Fatal(err)
	}
	second := save(1)
	third := save(2)
	if removed(first) || !removed(second) || removed(third) {
		t.Fatalf("só a segunda está sem uso: %v", e.prov.calls)
	}
	e.prov.fail["rmi"] = errors.New("docker fora") // só avisa
	if err := e.svc.DeleteBlueprint(ctx, e.bia, derivada.ID); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"ListBlueprints", "ListBlueprintVersions"} {
		db.Fail(method)
		if err := e.svc.RestoreBlueprint(ctx, e.ana, copia.ID); !errors.Is(err, storetest.ErrInjected) {
			t.Fatalf("%s: %v", method, err)
		}
	}
	db.Fail()
	if err := e.svc.RestoreBlueprint(ctx, e.ana, copia.ID); err != nil || !removed(first) || !removed(third) {
		t.Fatalf("restaurar: %v %v", err, e.prov.calls)
	}
}

func TestEdicoesInvalidas(t *testing.T) {
	ctx := context.Background()
	e, _ := withBuilder(setup(t, nil, nil), nil)
	copia, _ := e.svc.DuplicateBlueprint(ctx, e.ana, "linux-claude")
	for name, req := range map[string]cp.UpdateBlueprintRequest{
		"json":           {Devcontainer: "{"},
		"sem nome":       {Devcontainer: "{}"},
		"grande":         {Devcontainer: strings.Repeat(" ", 25<<10)},
		"invisível":      {Devcontainer: "{\"name\": \"a\"} // \u202e"},
		"escapado":       {Devcontainer: `{"name": "a\u202e"}`},
		"memória":        {Devcontainer: `{"name": "a", "hostRequirements": {"memory": "900gb"}}`},
		"disco demais":   {Devcontainer: `{"name": "a", "hostRequirements": {"storage": "101gb"}}`},
		"processadores":  {Devcontainer: `{"name": "a", "hostRequirements": {"cpus": 64}}`},
		"shell":          {Devcontainer: `{"name": "a", "customizations": {"remote-agents": {"agent": "bash"}}}`},
		"sem dockerfile": {Devcontainer: withDockerfile},
		"sem build":      {Devcontainer: `{"name": "a"}`, Dockerfile: "FROM img:dev"},
		"imagem alheia":  {Devcontainer: `{"name": "a", "image": "evil"}`},
		"FROM alheio":    {Devcontainer: withDockerfile, Dockerfile: "FROM evil"},
		"ADD":            {Devcontainer: withDockerfile, Dockerfile: "FROM img:dev\nADD http://x /x"},
	} {
		if _, _, err := e.svc.UpdateBlueprint(ctx, e.ana, copia.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Quem administra escolhe qualquer imagem; depois, ela vale para todos.
	outra := cp.UpdateBlueprintRequest{Devcontainer: `{"name": "Outra", "image": "registry/outra:1"}`}
	if _, _, err := e.svc.UpdateBlueprint(ctx, e.admin, "linux-claude", outra); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.UpdateBlueprint(ctx, e.ana, copia.ID, outra); err != nil {
		t.Fatal(err)
	}
}

func TestDuplicarCopiaOWorkspace(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nil, nil)
	salvo, err := e.svc.SaveBlueprint(ctx, e.ana, sandboxRodando(t, e).ID, cp.SaveBlueprintRequest{Name: strings.Repeat("n", 60)})
	if err != nil {
		t.Fatal(err)
	}
	copia, err := e.svc.DuplicateBlueprint(ctx, e.bia, salvo.ID)
	if err != nil || len([]rune(copia.Name)) != 60 {
		t.Fatalf("duplicar: %+v %v", copia, err)
	}
	if want := "copy " + salvo.TemplateVolume + " " + copia.TemplateVolume; !strings.Contains(strings.Join(e.prov.calls, "|"), want) {
		t.Fatalf("faltou %q em %v", want, e.prov.calls)
	}
	e.prov.fail["copy"] = errors.New("disco cheio")
	if _, err := e.svc.DuplicateBlueprint(ctx, e.bia, salvo.ID); err == nil || !strings.HasPrefix(e.prov.calls[len(e.prov.calls)-1], "delvol") {
		t.Fatalf("a cópia incompleta deveria ser removida: %v %v", err, e.prov.calls)
	}
}

func TestAgentePropoeMudancaNoBlueprint(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nil, nil)
	sb := sandboxRodando(t, e)
	edit := cp.UpdateBlueprintRequest{Devcontainer: `{"name": "Mudado"}`}
	if _, _, err := e.svc.ProposeBlueprintChange(ctx, sb.ID, "linux-claude", edit); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("Ana não edita o catálogo: %v", err)
	}
	copia, _ := e.svc.DuplicateBlueprint(ctx, e.ana, "linux-claude")
	if _, _, err := e.svc.ProposeBlueprintChange(ctx, sb.ID, copia.ID, cp.UpdateBlueprintRequest{Devcontainer: "{"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("proposta inválida: %v", err)
	}
	for _, id := range []string{"nada", copia.ID} {
		if _, _, err := e.svc.ProposeBlueprintChange(ctx, "sbx-nada", id, edit); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("sandbox inexistente: %v", err)
		}
	}
	if _, _, err := e.svc.ProposeBlueprintChange(ctx, sb.ID, "nada", edit); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("blueprint inexistente: %v", err)
	}
	p, _, err := e.svc.ProposeBlueprintChange(ctx, sb.ID, copia.ID, edit)
	if err != nil || p.BlueprintID != copia.ID {
		t.Fatalf("propor: %+v %v", p, err)
	}
	if d, err := e.svc.AgentBlueprint(ctx, sb.ID, copia.ID); err != nil || d.LatestVersion != 0 {
		t.Fatalf("nada muda antes da aprovação: %+v %v", d, err)
	}
	if _, err := e.svc.AgentBlueprint(ctx, "sbx-nada", copia.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox inexistente: %v", err)
	}
	bp, err := e.svc.ApproveProposal(ctx, e.ana, p.ID)
	if err != nil || bp.Name != "Mudado" || bp.Version != 1 {
		t.Fatalf("aprovar: %+v %v", bp, err)
	}
	// Uma proposta feita sobre uma versão antiga não passa por cima da nova.
	p, _, _ = e.svc.ProposeBlueprintChange(ctx, sb.ID, copia.ID, edit)
	if _, err := e.svc.ApproveProposal(ctx, e.ana, p.ID); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("proposta antiga: %v", err)
	}
}

func TestVersoesComOBancoForaDoAr(t *testing.T) {
	ctx := context.Background()
	e, db := withBuilder(setup(t, nil, nil), func(provider.BuildRequest, io.Writer) error { return nil })
	plain := cp.UpdateBlueprintRequest{Devcontainer: `{"name": "a"}`}
	build := cp.UpdateBlueprintRequest{Devcontainer: withDockerfile, Dockerfile: "FROM img:dev"}
	update := func(req cp.UpdateBlueprintRequest) func() error {
		return func() error { _, _, err := e.svc.UpdateBlueprint(ctx, e.admin, "linux-claude", req); return err }
	}
	detail := func() error { _, err := e.svc.BlueprintDetail(ctx, e.admin, "linux-claude"); return err }
	restore := func() error { return e.svc.RestoreBlueprint(ctx, e.admin, "linux-claude") }
	duplicate := func() error { _, err := e.svc.DuplicateBlueprint(ctx, e.admin, "linux-claude"); return err }
	for _, c := range []struct {
		fail string
		op   func() error
	}{
		{"ReadyBlueprintVersions", update(plain)}, {"ListBlueprintVersions", update(plain)}, {"CreateBlueprintVersion", update(plain)},
		{"CreateBlueprintVersion", update(build)}, {"ReadyBlueprintVersions", detail}, {"ListBlueprintVersions", detail},
		{"ReadyBlueprintVersions", restore}, {"DeleteBlueprintVersions", restore},
		{"ReadyBlueprintVersions", duplicate}, {"CreateBlueprint", duplicate},
		{"FailBuildingVersions", func() error { return e.svc.Reconcile(ctx) }},
	} {
		db.Fail(c.fail)
		if err := c.op(); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", c.fail, err)
		}
	}
	// Sem conseguir gravar o resultado, o reinício marca o build como falho.
	db.Fail("UpdateBlueprintVersion")
	if err := update(build)(); err != nil {
		t.Fatal(err)
	}
	e.svc.Wait()
	db.Fail()
	if err := e.svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if d, _ := e.svc.BlueprintDetail(ctx, e.admin, "linux-claude"); d.Versions[0].Status != cp.VersionFailed {
		t.Fatalf("interrompido: %+v", d.Versions[0])
	}
	// Uma versão ilegível no banco não derruba o blueprint.
	_ = e.store.CreateBlueprintVersion(ctx, cp.BlueprintVersion{BlueprintID: "linux-claude", Version: 9, Devcontainer: "{", Status: cp.VersionReady})
	if list, err := e.svc.Blueprints(ctx); err != nil || list[0].Name != "Linux + Claude Code" {
		t.Fatalf("ilegível: %+v %v", list, err)
	}
}
