package blueprints_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

// withBuilder troca o serviço por um que constrói imagens, com falhas no banco sob demanda.
func withBuilder(e cptest.Env, build func(provider.BuildRequest, io.Writer) error) (cptest.Env, *storetest.Faulty) {
	db := storetest.NewFaulty(e.Store)
	e.Build(cp.Config{
		AgentKeys: agenttoken.Keys{Current: cptest.Key}, SandboxImage: "img:dev", Network: "sbx-net", EgressProxy: "http://egress:3128", MaxPerUser: 5,
	}, db, &cptest.Builder{Provider: e.Prov, Build: build}, nil, nil)
	return e, db
}

const withDockerfile = `{"name": "Com jq", "build": {"dockerfile": "Dockerfile"}, "hostRequirements": {"memory": "4gb"}}`

func TestEditarBlueprintComImagemPronta(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	d, err := e.Blueprints.Detail(ctx, e.Ana, "linux-claude")
	if err != nil || d.Editable || d.CanBuild || d.LatestVersion != 0 || !strings.Contains(d.Devcontainer, `"agent": "claude"`) {
		t.Fatalf("original: %+v %v", d, err)
	}
	edit := blueprints.UpdateRequest{Devcontainer: `{"name": "Novo nome", "postStartCommand": "npm ci", "forwardPorts": [1],
		"customizations": {"remote-agents": {"instructions": "Leia o README."}}}`}
	if _, _, err := e.Blueprints.Update(ctx, e.Ana, "linux-claude", edit); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("o catálogo é de quem administra: %v", err)
	}
	v, warnings, err := e.Blueprints.Update(ctx, e.Admin, "linux-claude", edit)
	if err != nil || v.Version != 1 || v.Status != cp.VersionReady || len(warnings) != 1 {
		t.Fatalf("editar: %+v %v %v", v, warnings, err)
	}
	if _, _, err := e.Blueprints.Update(ctx, e.Admin, "linux-claude", edit); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("edição sobre versão antiga: %v", err)
	}
	cptest.RunningSandbox(t, e)
	got := e.Prov.Specs[0]
	if got.Env["AGENTD_SETUP"] != "npm ci" || !strings.Contains(got.Env["AGENTD_CONTEXT"], "Leia o README.\n\n## Recursos desta sandbox") ||
		got.Env["AGENTD_SESSION_INIT"] != "claude" || got.Image != "img:dev" || got.HelperImage != "img:dev" {
		t.Fatalf("sandbox nova: %+v", got)
	}
	if err := e.Blueprints.Restore(ctx, e.Ana, "linux-claude"); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("restaurar sem permissão: %v", err)
	}
	if err := e.Blueprints.Restore(ctx, e.Admin, "linux-claude"); err != nil {
		t.Fatal(err)
	}
	if d, _ := e.Blueprints.Detail(ctx, e.Admin, "linux-claude"); d.Name != "Linux + Claude Code" || !d.Editable || len(d.Versions) != 0 {
		t.Fatalf("restaurado: %+v", d)
	}
	edit.Devcontainer, edit.Dockerfile = withDockerfile, "FROM img:dev"
	if _, _, err := e.Blueprints.Update(ctx, e.Admin, "linux-claude", edit); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("provider que não constrói: %v", err)
	}
}

func TestConstruirAImagemDoBlueprint(t *testing.T) {
	ctx := context.Background()
	started, finish := make(chan provider.BuildRequest), make(chan error)
	e, _ := withBuilder(cptest.Setup(t, nil, nil), func(req provider.BuildRequest, log io.Writer) error {
		_, _ = log.Write([]byte("\x1b[91mpasso 1\x1b[0m\r\n" + strings.Repeat("x", 70<<10) + "fim\n"))
		started <- req
		return <-finish
	})
	copia, err := e.Blueprints.Duplicate(ctx, e.Ana, "linux-claude")
	if err != nil || copia.Name != "Linux + Claude Code (cópia)" || copia.CreatedBy != e.Ana.ID {
		t.Fatalf("duplicar: %+v %v", copia, err)
	}
	edit := blueprints.UpdateRequest{Devcontainer: withDockerfile, Dockerfile: "FROM img:dev\nUSER root\nRUN apt-get install -y jq\nUSER dev\n"}
	if v, _, err := e.Blueprints.Update(ctx, e.Ana, copia.ID, edit); err != nil || v.Status != cp.VersionBuilding {
		t.Fatalf("editar: %+v %v", v, err)
	}
	req := <-started
	if req.Network != "sbx-net" || req.Proxy != "http://egress:3128" || req.Dockerfile != edit.Dockerfile {
		t.Fatalf("build: %+v", req)
	}
	d, _ := e.Blueprints.Detail(ctx, e.Ana, copia.ID)
	if !d.CanBuild || d.Version != 0 || d.LatestVersion != 1 || d.Versions[0].Status != cp.VersionBuilding || !strings.HasSuffix(d.Versions[0].Log, "fim\n") {
		t.Fatalf("durante o build vale a original: %+v", d.Blueprint)
	}
	edit.BaseVersion = 1
	if _, _, err := e.Blueprints.Update(ctx, e.Ana, copia.ID, edit); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("editar durante o build: %v", err)
	}
	if err := e.Blueprints.Restore(ctx, e.Ana, copia.ID); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("restaurar durante o build: %v", err)
	}
	finish <- nil
	e.Svc.Wait()
	d, _ = e.Blueprints.Detail(ctx, e.Bia, copia.ID)
	if d.Version != 1 || d.Name != "Com jq" || d.MemoryMB != 4096 || d.Image != req.Tag || d.Editable {
		t.Fatalf("pronta: %+v", d.Blueprint)
	}

	// Uma falha aparece no log e não afeta a versão em vigor.
	if _, _, err := e.Blueprints.Update(ctx, e.Ana, copia.ID, edit); err != nil {
		t.Fatal(err)
	}
	if second := <-started; second.Tag == req.Tag {
		t.Fatal("cada versão tem a própria imagem")
	}
	finish <- errors.New("apt falhou")
	e.Svc.Wait()
	d, _ = e.Blueprints.Detail(ctx, e.Ana, copia.ID)
	if d.Version != 1 || d.LatestVersion != 2 || d.Versions[0].Status != cp.VersionFailed || !strings.Contains(d.Versions[0].Log, "Erro: apt falhou") || d.Versions[1].Log != "" {
		t.Fatalf("falha: %+v", d.Versions[0].Status)
	}
	if err := e.Blueprints.Delete(ctx, e.Ana, copia.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.Store.ListBlueprintVersions(ctx, copia.ID); len(list) != 0 {
		t.Fatalf("versões sem blueprint: %+v", list)
	}
}

func TestImagensSemUsoSaoApagadas(t *testing.T) {
	ctx := context.Background()
	e, db := withBuilder(cptest.Setup(t, nil, nil), func(provider.BuildRequest, io.Writer) error { return nil })
	copia, _ := e.Blueprints.Duplicate(ctx, e.Ana, "linux-claude")
	save := func(base int) string {
		t.Helper()
		v, _, err := e.Blueprints.Update(ctx, e.Ana, copia.ID, blueprints.UpdateRequest{Devcontainer: withDockerfile, Dockerfile: "FROM img:dev", BaseVersion: base})
		if err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		return "rmi " + v.Image
	}
	removed := func(call string) bool { return strings.Contains(strings.Join(e.Prov.Calls, "|"), call) }
	first := save(0)
	if removed("rmi ") { // com o espaço: o ID sorteado pode ter essas letras
		t.Fatalf("a imagem em vigor fica: %v", e.Prov.Calls)
	}
	derivada, err := e.Blueprints.Duplicate(ctx, e.Bia, copia.ID) // usa a primeira imagem
	if err != nil {
		t.Fatal(err)
	}
	second := save(1)
	third := save(2)
	if removed(first) || !removed(second) || removed(third) {
		t.Fatalf("só a segunda está sem uso: %v", e.Prov.Calls)
	}
	e.Prov.Fail["rmi"] = errors.New("docker fora") // só avisa
	if err := e.Blueprints.Delete(ctx, e.Bia, derivada.ID); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"ListBlueprints", "ListBlueprintVersions"} {
		db.Fail(method)
		if err := e.Blueprints.Restore(ctx, e.Ana, copia.ID); !errors.Is(err, storetest.ErrInjected) {
			t.Fatalf("%s: %v", method, err)
		}
	}
	db.Fail()
	if err := e.Blueprints.Restore(ctx, e.Ana, copia.ID); err != nil || !removed(first) || !removed(third) {
		t.Fatalf("restaurar: %v %v", err, e.Prov.Calls)
	}
}

// O registry apaga por digest: tirar a versão antiga levaria junto a que está em vigor,
// se as duas têm o mesmo conteúdo.
func TestVersoesComOMesmoConteudo(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.WithBuilder(e.Store, func(provider.BuildRequest, io.Writer) error { return nil })
	e.Builder.Content = func(req provider.BuildRequest) string { return req.Dockerfile }
	copia, _ := e.Blueprints.Duplicate(ctx, e.Ana, "linux-claude")
	var images []string
	for i, dockerfile := range []string{"FROM img:dev", "FROM img:dev", "FROM img:dev\nRUN true"} {
		v, _, err := e.Blueprints.Update(ctx, e.Ana, copia.ID, blueprints.UpdateRequest{Devcontainer: withDockerfile, Dockerfile: dockerfile, BaseVersion: i})
		if err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		images = append(images, v.Image)
		if _, err := e.Builder.ResolveImage(ctx, v.Image); err != nil {
			t.Fatalf("a versão %d está em vigor e perdeu a imagem: %v", i+1, err)
		}
	}
	for _, image := range images[:2] {
		if _, err := e.Builder.ResolveImage(ctx, image); !errors.Is(err, provider.ErrNotFound) {
			t.Fatalf("ninguém mais usa %s: %v", image, err)
		}
	}
}

func TestEdicoesInvalidas(t *testing.T) {
	ctx := context.Background()
	e, _ := withBuilder(cptest.Setup(t, nil, nil), nil)
	copia, _ := e.Blueprints.Duplicate(ctx, e.Ana, "linux-claude")
	for name, req := range map[string]blueprints.UpdateRequest{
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
		if _, _, err := e.Blueprints.Update(ctx, e.Ana, copia.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Quem administra escolhe qualquer imagem; depois, ela vale para todos.
	outra := blueprints.UpdateRequest{Devcontainer: `{"name": "Outra", "image": "registry/outra:1"}`}
	if _, _, err := e.Blueprints.Update(ctx, e.Admin, "linux-claude", outra); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Blueprints.Update(ctx, e.Ana, copia.ID, outra); err != nil {
		t.Fatal(err)
	}
}

func TestDuplicarCopiaOWorkspace(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	salvo, err := e.Blueprints.Save(ctx, e.Ana, cptest.RunningSandbox(t, e).ID, blueprints.SaveRequest{Name: strings.Repeat("n", 60)})
	if err != nil {
		t.Fatal(err)
	}
	copia, err := e.Blueprints.Duplicate(ctx, e.Bia, salvo.ID)
	if err != nil || len([]rune(copia.Name)) != 60 {
		t.Fatalf("duplicar: %+v %v", copia, err)
	}
	if want := "copy " + salvo.TemplateVolume + " " + copia.TemplateVolume; !strings.Contains(strings.Join(e.Prov.Calls, "|"), want) {
		t.Fatalf("faltou %q em %v", want, e.Prov.Calls)
	}
	e.Prov.Fail["copy"] = errors.New("disco cheio")
	if _, err := e.Blueprints.Duplicate(ctx, e.Bia, salvo.ID); err == nil || !strings.HasPrefix(e.Prov.Calls[len(e.Prov.Calls)-1], "delvol") {
		t.Fatalf("a cópia incompleta deveria ser removida: %v %v", err, e.Prov.Calls)
	}
}

func TestAgentePropoeMudancaNoBlueprint(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	edit := blueprints.UpdateRequest{Devcontainer: `{"name": "Mudado"}`}
	if _, _, err := e.Blueprints.ProposeChange(ctx, sb.ID, "linux-claude", edit); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("Ana não edita o catálogo: %v", err)
	}
	copia, _ := e.Blueprints.Duplicate(ctx, e.Ana, "linux-claude")
	if _, _, err := e.Blueprints.ProposeChange(ctx, sb.ID, copia.ID, blueprints.UpdateRequest{Devcontainer: "{"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("proposta inválida: %v", err)
	}
	for _, id := range []string{"nada", copia.ID} {
		if _, _, err := e.Blueprints.ProposeChange(ctx, "sbx-nada", id, edit); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("sandbox inexistente: %v", err)
		}
	}
	if _, _, err := e.Blueprints.ProposeChange(ctx, sb.ID, "nada", edit); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("blueprint inexistente: %v", err)
	}
	p, _, err := e.Blueprints.ProposeChange(ctx, sb.ID, copia.ID, edit)
	if err != nil || p.BlueprintID != copia.ID {
		t.Fatalf("propor: %+v %v", p, err)
	}
	if d, err := e.Blueprints.AgentRead(ctx, sb.ID, copia.ID); err != nil || d.LatestVersion != 0 {
		t.Fatalf("nada muda antes da aprovação: %+v %v", d, err)
	}
	if _, err := e.Blueprints.AgentRead(ctx, "sbx-nada", copia.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox inexistente: %v", err)
	}
	bp, err := e.Blueprints.ApproveProposal(ctx, e.Ana, p.ID, "")
	if err != nil || bp.Name != "Mudado" || bp.Version != 1 {
		t.Fatalf("aprovar: %+v %v", bp, err)
	}
	// Uma proposta feita sobre uma versão antiga não passa por cima da nova.
	p, _, _ = e.Blueprints.ProposeChange(ctx, sb.ID, copia.ID, edit)
	if _, err := e.Blueprints.ApproveProposal(ctx, e.Ana, p.ID, ""); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("proposta antiga: %v", err)
	}
}

func TestVersoesComOBancoForaDoAr(t *testing.T) {
	ctx := context.Background()
	e, db := withBuilder(cptest.Setup(t, nil, nil), func(provider.BuildRequest, io.Writer) error { return nil })
	plain := blueprints.UpdateRequest{Devcontainer: `{"name": "a"}`}
	build := blueprints.UpdateRequest{Devcontainer: withDockerfile, Dockerfile: "FROM img:dev"}
	update := func(req blueprints.UpdateRequest) func() error {
		return func() error { _, _, err := e.Blueprints.Update(ctx, e.Admin, "linux-claude", req); return err }
	}
	detail := func() error { _, err := e.Blueprints.Detail(ctx, e.Admin, "linux-claude"); return err }
	restore := func() error { return e.Blueprints.Restore(ctx, e.Admin, "linux-claude") }
	duplicate := func() error { _, err := e.Blueprints.Duplicate(ctx, e.Admin, "linux-claude"); return err }
	for _, c := range []struct {
		fail string
		op   func() error
	}{
		{"ReadyBlueprintVersions", update(plain)}, {"ListBlueprintVersions", update(plain)}, {"CreateBlueprintVersion", update(plain)},
		{"CreateBlueprintVersion", update(build)}, {"ReadyBlueprintVersions", detail}, {"ListBlueprintVersions", detail},
		{"ReadyBlueprintVersions", restore}, {"DeleteBlueprintVersions", restore},
		{"ReadyBlueprintVersions", duplicate}, {"CreateBlueprint", duplicate},
		{"FailBuildingVersions", func() error { return e.Blueprints.Reconcile(ctx) }},
	} {
		db.Fail(c.fail)
		if err := c.op(); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", c.fail, err)
		}
	}
	// Sem conseguir gravar o resultado, o reinício marca o build como falho.
	db.Fail("SaveBuild")
	if err := update(build)(); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	db.Fail()
	if err := e.Blueprints.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if d, _ := e.Blueprints.Detail(ctx, e.Admin, "linux-claude"); d.Versions[0].Status != cp.VersionFailed {
		t.Fatalf("interrompido: %+v", d.Versions[0])
	}
	// Uma versão ilegível no banco não derruba o blueprint.
	_ = e.Store.CreateBlueprintVersion(ctx, cp.BlueprintVersion{BlueprintID: "linux-claude", Version: 9, Devcontainer: "{", Status: cp.VersionReady})
	if list, err := e.Blueprints.All(ctx); err != nil || list[0].Name != "Linux + Claude Code" {
		t.Fatalf("ilegível: %+v %v", list, err)
	}
}

// Uma construção que já não vale não escreve por cima de quem ficou no lugar dela,
// e a imagem que ela deixou sai.
func TestConstrucaoCanceladaNaoGrava(t *testing.T) {
	for _, c := range []struct {
		name string
		stop func(e cptest.Env) error
		want string // a situação da versão 1 no fim
	}{
		{"cancelada", func(e cptest.Env) error { return e.Store.FailBuildingVersions(t.Context(), "Cancelada") }, cp.VersionFailed},
		{"restaurado e editado de novo", func(e cptest.Env) error {
			return errors.Join(e.Store.DeleteBlueprintVersions(t.Context(), "linux-claude"),
				e.Store.CreateBlueprintVersion(t.Context(), cp.BlueprintVersion{BlueprintID: "linux-claude", Version: 1, Image: "outra", Status: cp.VersionBuilding}))
		}, cp.VersionBuilding},
	} {
		for _, result := range []error{nil, errors.New("apt falhou")} {
			started, finish := make(chan provider.BuildRequest), make(chan error)
			e := cptest.Setup(t, nil, nil)
			e.WithBuilder(e.Store, func(req provider.BuildRequest, _ io.Writer) error {
				started <- req
				return <-finish
			})
			edit := blueprints.UpdateRequest{Devcontainer: withDockerfile, Dockerfile: "FROM img:dev"}
			if _, _, err := e.Blueprints.Update(t.Context(), e.Admin, "linux-claude", edit); err != nil {
				t.Fatal(err)
			}
			req := <-started
			if err := c.stop(e); err != nil {
				t.Fatal(err)
			}
			finish <- result
			e.Svc.Wait()
			list, err := e.Store.ListBlueprintVersions(t.Context(), "linux-claude")
			if err != nil || len(list) != 1 || list[0].Status != c.want || list[0].Proof.Digest != "" || strings.Contains(list[0].Log, "apt falhou") {
				t.Errorf("%s, build com %v: %+v %v", c.name, result, list, err)
			}
			if _, err := e.Builder.ResolveImage(t.Context(), req.Tag); !errors.Is(err, provider.ErrNotFound) {
				t.Errorf("%s, build com %v: a imagem ficou para trás", c.name, result)
			}
		}
	}
}
