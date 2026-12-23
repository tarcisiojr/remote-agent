package blueprints_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

// savedSetup é upkeepSetup com um blueprint que a Ana salvou de uma sandbox, sem nenhuma
// edição, e com o teste e o repositório escolhidos.
func savedSetup(t *testing.T) *upkeepEnv {
	t.Helper()
	e := upkeepSetup(t, nil)
	sb := cptest.RunningSandbox(t, e.Env)
	b, err := e.Blueprints.Save(t.Context(), e.Ana, sb.ID, blueprints.SaveRequest{Name: "Api pronta"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.Delete(t.Context(), e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	e.id = b.ID
	e.set(t, e.Ana, blueprints.UpkeepRequest{Test: true, RepoURL: upkeepRepo, Branch: "dev"})
	e.answer(protocol.Trial{Passed: true, Updated: true, Commit: commit, Output: "ok\n"})
	return e
}

func withWorkspace(req blueprints.UpkeepRequest) blueprints.UpkeepRequest {
	req.Workspace = true
	return req
}

func (e *upkeepEnv) volume(t *testing.T) string {
	t.Helper()
	b, err := e.Blueprints.ByID(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	return b.TemplateVolume
}

// calls são as chamadas ao provider que começam com prefix, sem ele.
func (e *upkeepEnv) calls(prefix string) (out []string) {
	for _, c := range slices.Clone(e.Prov.Calls) {
		if rest, ok := strings.CutPrefix(c, prefix+" "); ok {
			out = append(out, rest)
		}
	}
	return out
}

// copies são os volumes que as atualizações criaram.
func (e *upkeepEnv) copies() (out []string) {
	for _, c := range e.calls("snapshot") {
		if _, to, _ := strings.Cut(c, " "); to != blueprints.TemplateVolume(e.id) {
			out = append(out, to)
		}
	}
	return out
}

func (e *upkeepEnv) refreshNow(t *testing.T) cp.BlueprintRun {
	t.Helper()
	run, err := e.Blueprints.StartRun(t.Context(), e.Ana, e.id, blueprints.RunRequest{Kind: cp.RunWorkspace})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// leftNothing confere que o blueprint e o workspace são os de antes, e que nenhuma cópia ficou.
func (e *upkeepEnv) leftNothing(t *testing.T, volume string) {
	t.Helper()
	e.Svc.Wait()
	if got := e.volume(t); got != volume || e.detail(t).Version != 0 {
		t.Fatalf("vale %s, versão %d", got, e.detail(t).Version)
	}
	gone := e.calls("delvol")
	if slices.Contains(gone, volume) {
		t.Fatal("o workspace em uso foi apagado")
	}
	for _, c := range e.copies() {
		if !slices.Contains(gone, c) {
			t.Errorf("a cópia %s ficou", c)
		}
	}
	if list, err := e.Store.OldWorkspaces(t.Context(), time.Now().Add(100*24*time.Hour)); err != nil || len(list) != 0 {
		t.Errorf("anotados: %v %v", list, err)
	}
}

func TestAtualizarOWorkspaceSalvo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := savedSetup(t)
		first := e.volume(t)
		if u, err := e.Blueprints.Upkeep(t.Context(), e.Ana, e.id); err != nil || !u.Refreshable || !u.Saved || u.InForce == nil || u.InForce.Version != 0 || !strings.Contains(u.InForce.Devcontainer, "Api pronta") {
			t.Fatalf("há o que atualizar, e a pessoa lê os arquivos: %+v %v", u, err)
		}
		if u := e.set(t, e.Ana, withWorkspace(weekly)); !u.Workspace || !u.Refresh || u.NextRunAt == nil {
			t.Fatalf("ligada: %+v", u)
		}
		if a := e.audited(t, "blueprint.upkeep"); !strings.Contains(strings.Join(a, "|"), "atualização do workspace salvo ligado") {
			t.Errorf("auditoria: %q", a)
		}
		e.Prov.Hook = func(call string) {
			if strings.HasPrefix(call, "snapshot ") {
				if got := e.volume(t); got != first {
					t.Errorf("durante a cópia vale o anterior: %s", got)
				}
				from := strings.TrimPrefix(strings.Fields(call)[1], "ra-ws-")
				if up, _ := e.Prov.Running(t.Context(), "ref-"+from); up {
					t.Error("a sandbox precisa estar parada durante a cópia")
				}
			}
		}
		time.Sleep(8 * 24 * time.Hour)
		e.pass(t, 2)
		trial := e.Prov.Specs[len(e.Prov.Specs)-1]
		if trial.TemplateVolume != first || trial.TemplateRoom != 2 || trial.Env["AGENTD_TRIAL_SAVED"] != "true" || trial.LoginVolume != "" || trial.Env["AGENTD_REPO_URL"] != upkeepRepo {
			t.Fatalf("a sandbox de teste: %+v", trial)
		}
		e.pass(t, 6)
		second, run, d := e.volume(t), e.last(t), e.detail(t)
		if second == first || !strings.HasPrefix(second, first+"-") || !slices.Equal(e.copies(), []string{second}) {
			t.Fatalf("o workspace novo: %s, cópias %v", second, e.copies())
		}
		if run.Kind != cp.RunWorkspace || run.State != cp.RunDone || run.Commit != commit || run.Log != "ok\n" || d.Version != 1 || !d.Versions[0].Automatic || len(e.trials(t)) != 0 {
			t.Fatalf("rodada: %+v, versão %d", run, d.Version)
		}
		if !slices.Contains(e.meter.runs, "workspace schedule done") || len(e.told) != 0 {
			t.Errorf("medida e avisos: %v %v", e.meter.runs, e.told)
		}
		e.Prov.Hook = nil

		// Quem ainda copia o anterior termina: ele só sai depois da carência.
		if slices.Contains(e.calls("delvol"), first) {
			t.Fatal("cedo demais")
		}
		e.Prov.Fail["delvol"] = provider.ErrInUse
		time.Sleep(2 * time.Hour)
		if e.pass(t, 1); len(e.calls("delvol")) == 0 {
			t.Fatal("passada a carência, tenta apagar")
		}
		e.Prov.Fail["delvol"] = nil
		e.pass(t, 1)
		if list, _ := e.Store.OldWorkspaces(t.Context(), time.Now().Add(time.Hour)); len(list) != 0 || !slices.Contains(e.calls("delvol"), first) {
			t.Fatalf("o que estava em uso sai na próxima: %v", list)
		}

		// A sandbox nova e a cópia saem do novo. Voltar aos arquivos originais o mantém.
		if _, err := e.Svc.CreateSandbox(t.Context(), e.Bia, cp.CreateSandboxRequest{Blueprint: e.id}); err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		if spec := e.Prov.Specs[len(e.Prov.Specs)-1]; spec.TemplateVolume != second || spec.TemplateRoom != 0 || spec.Env["AGENTD_TRIAL_SAVED"] != "" {
			t.Fatalf("a sandbox nova: %+v", spec)
		}
		if err := e.Blueprints.Restore(t.Context(), e.Ana, e.id); err != nil {
			t.Fatal(err)
		}
		if e.volume(t) != second || slices.Contains(e.calls("delvol"), second) {
			t.Fatal("restaurar os arquivos não volta o workspace")
		}
	})
}

// O que não deixa o workspace novo valer mantém o antigo inteiro, sem deixar volume.
func TestOWorkspaceQueNaoAtualizaFicaComoEstava(t *testing.T) {
	during := func(do func(e *upkeepEnv)) func(*upkeepEnv) {
		return func(e *upkeepEnv) {
			e.Prov.Hook = func(call string) {
				if strings.HasPrefix(call, "snapshot ") {
					do(e)
				}
			}
		}
	}
	conflict := protocol.Trial{Step: protocol.TrialPrepare, Error: "error: README.md would be overwritten"}
	for name, c := range map[string]struct {
		change func(e *upkeepEnv)
		want   string
	}{
		"conflito com o remoto": {func(e *upkeepEnv) { e.answer(conflict) }, "o workspace salvo não recebeu o código novo"},
		"a preparação falha":    {func(e *upkeepEnv) { e.answer(protocol.Trial{Step: protocol.TrialPrepare, Updated: true}) }, "a preparação da sandbox não terminou"},
		"o comando falha":       {func(e *upkeepEnv) { e.answer(protocol.Trial{Step: protocol.TrialChecks, Updated: true, ExitCode: 1}) }, "os comandos do teste"},
		"agentd antigo":         {func(e *upkeepEnv) { e.answer(protocol.Trial{Passed: true}) }, "anterior a este recurso"},
		"credencial no caminho": {func(e *upkeepEnv) { e.Prov.Fail["snapshot"] = provider.ErrCredentialsFound }, "ficou com credenciais"},
		"disco cheio":           {func(e *upkeepEnv) { e.Prov.Fail["snapshot"] = provider.ErrNoSpace }, "não há espaço em disco"},
		"o provider falha":      {func(e *upkeepEnv) { e.Prov.Fail["snapshot"] = errors.New("https://interno.example.com") }, "a cópia do workspace falhou"},
		"repositório recusado":  {during(func(e *upkeepEnv) { _ = cptest.SetOrganizationRepos(e.ctx, e.Store, cp.RepoRule{}) }), "não deixam mais ler o repositório"},
		"a pessoa saiu":         {during(func(e *upkeepEnv) { _ = e.Store.SetUserAccess(e.ctx, e.Ana.ID, cp.RoleDev, true) }), "não alcança mais"},
	} {
		t.Run(name, bubble(func(t *testing.T) {
			e := savedSetup(t)
			e.ctx = t.Context()
			first := e.volume(t)
			e.refreshNow(t)
			c.change(e)
			e.pass(t, 7)
			run := e.last(t)
			if run.State != cp.RunFailed || !strings.Contains(run.Error, c.want) || strings.Contains(run.Error+run.Log, "interno.example.com") {
				t.Fatalf("rodada: %+v", run)
			}
			if len(e.told) != 1 || !strings.Contains(e.told[0], "A original continua valendo") {
				t.Errorf("aviso: %q", e.told)
			}
			e.leftNothing(t, first)
		}))
	}
}

func TestPararNoMeioDaCopiaNaoDeixaNada(t *testing.T) {
	for name, stop := range map[string]func(e *upkeepEnv, run cp.BlueprintRun) error{
		"cancelar": func(e *upkeepEnv, run cp.BlueprintRun) error {
			return e.Blueprints.CancelRun(e.ctx, e.Ana, e.id, run.ID)
		},
		"voltar aos arquivos": func(e *upkeepEnv, _ cp.BlueprintRun) error { return e.Blueprints.Restore(e.ctx, e.Ana, e.id) },
		"desligar": func(e *upkeepEnv, _ cp.BlueprintRun) error {
			_, err := e.Blueprints.SetUpkeep(e.ctx, e.Ana, e.id, blueprints.UpkeepRequest{Test: true, RepoURL: upkeepRepo, Branch: "dev"})
			return err
		},
	} {
		t.Run(name, bubble(func(t *testing.T) {
			e := savedSetup(t)
			e.ctx = t.Context()
			first := e.volume(t)
			e.set(t, e.Ana, withWorkspace(weekly))
			time.Sleep(8 * 24 * time.Hour)
			var stopped error
			e.Prov.Hook = func(call string) {
				if strings.HasPrefix(call, "snapshot ") {
					stopped = stop(e, e.last(t))
				}
			}
			e.pass(t, 7)
			if stopped != nil || len(e.copies()) != 1 || e.last(t).State != cp.RunCanceled || len(e.told) != 0 {
				t.Fatalf("%v %v %+v %v", stopped, e.copies(), e.last(t), e.told)
			}
			if len(e.trials(t)) != 0 {
				t.Error("a sandbox de teste precisa sair")
			}
			e.leftNothing(t, first)
		}))
	}
}

func TestApagarOBlueprintNoMeioDaCopia(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := savedSetup(t)
		first := e.volume(t)
		e.refreshNow(t)
		e.Prov.Hook = func(call string) {
			if strings.HasPrefix(call, "snapshot ") {
				if err := e.Blueprints.Delete(t.Context(), e.Ana, e.id); err != nil {
					t.Error(err)
				}
			}
		}
		e.pass(t, 7)
		gone := e.calls("delvol")
		if copies := e.copies(); len(copies) != 1 || !slices.Contains(gone, copies[0]) || !slices.Contains(gone, first) {
			t.Fatalf("cópias %v, apagados %v", copies, gone)
		}
	})
}

// O que se perde quando o banco falha, ou a plataforma cai, recomeça da sandbox parada.
func TestACopiaRecomecaDaSandboxParada(t *testing.T) {
	for name, method := range map[string]string{"antes de anotar": "AddOldWorkspace", "ao ler a rodada": "GetRun", "ao terminar": "FinishRun"} {
		t.Run(name, bubble(func(t *testing.T) {
			e := savedSetup(t)
			first := e.volume(t)
			e.refreshNow(t)
			for e.last(t).State != cp.RunSaving {
				e.pass(t, 1)
			}
			e.pass(t, 1) // para
			e.db.Fail(method)
			_, _ = e.Blueprints.Round(t.Context())
			e.Svc.Wait()
			e.db.Fail()
			if run := e.last(t); run.State != cp.RunSaving || e.volume(t) != first {
				t.Fatalf("ainda salvando: %+v", run)
			}
			e.restart(cptest.Secrets{GitLab: &cptest.Credential{BaseURL: "https://gitlab.example.com", Token: "glpat"}})
			e.pass(t, 2)
			if run := e.last(t); run.State != cp.RunDone || run.Log != "ok\n" || run.Commit != commit || e.volume(t) == first {
				t.Fatalf("terminou: %+v", run)
			}
			for _, c := range e.copies() {
				if c != e.volume(t) && !slices.Contains(e.calls("delvol"), c) {
					t.Errorf("a cópia %s ficou", c)
				}
			}
		}))
	}
}

func TestASandboxQueNaoParaNaoSeguraARodada(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := savedSetup(t)
		first := e.volume(t)
		e.refreshNow(t)
		e.Prov.Fail["stop"] = errors.New("não para")
		e.pass(t, 4)
		time.Sleep(time.Hour)
		e.pass(t, 8)
		if run := e.last(t); run.State != cp.RunFailed || len(e.copies()) != 0 {
			t.Fatalf("%+v", run)
		}
		e.leftNothing(t, first)
	})
}

// Com Dockerfile, buscar o código é uma escolha à parte, e uma correção só refaz a imagem.
func TestSalvoComDockerfile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := savedSetup(t)
		first := e.volume(t)
		e.save(t, e.Ana, 0, withDockerfile, "FROM img:dev")
		if e.pass(t, 5); e.detail(t).Version != 1 {
			t.Fatalf("%+v", e.last(t))
		}
		e.set(t, e.Ana, weekly)
		time.Sleep(8 * 24 * time.Hour)
		if e.pass(t, 6); e.last(t).Kind != cp.RunImage || e.last(t).State != cp.RunDone || e.volume(t) != first {
			t.Fatalf("sem a opção, só a imagem: %+v", e.last(t))
		}
		e.set(t, e.Ana, withWorkspace(weekly))
		time.Sleep(8 * 24 * time.Hour)
		image := e.detail(t).Image
		e.pass(t, 9)
		if run, d := e.last(t), e.detail(t); run.Kind != cp.RunWorkspace || run.State != cp.RunDone || d.Image == image || d.Version != 3 || e.volume(t) == first {
			t.Fatalf("com ela, os dois: %+v versão %d", run, d.Version)
		}
		// A edição de uma pessoa fica com o workspace atualizado.
		now := e.volume(t)
		e.save(t, e.Ana, 3, onlyFiles, "")
		if e.pass(t, 5); e.detail(t).Version != 4 || e.volume(t) != now {
			t.Fatalf("depois de editar: versão %d, %s", e.detail(t).Version, e.volume(t))
		}
	})
}

func TestEscolherAAtualizacaoDoWorkspace(t *testing.T) {
	ctx, e := t.Context(), savedSetup(t)
	ask := func(user cp.User, change func(*blueprints.UpkeepRequest)) error {
		req := withWorkspace(weekly)
		req.FilesDigest = e.digest(t)
		change(&req)
		_, err := e.Blueprints.SetUpkeep(ctx, user, e.id, req)
		return err
	}
	for name, change := range map[string]func(*blueprints.UpkeepRequest){
		"sem repositório":      func(r *blueprints.UpkeepRequest) { r.RepoURL, r.Branch = "", "" },
		"sem o teste":          func(r *blueprints.UpkeepRequest) { r.Test = false },
		"só a imagem, sem ela": func(r *blueprints.UpkeepRequest) { r.Workspace = false },
	} {
		if err := ask(e.Ana, change); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := ask(e.Ana, func(r *blueprints.UpkeepRequest) { r.FilesDigest = "outro" }); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "versão original") {
		t.Errorf("arquivos que a pessoa não leu: %v", err)
	}
	if err := ask(e.Bia, func(*blueprints.UpkeepRequest) {}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("quem não edita: %v", err)
	}
	// Já ligada, as mesmas regras valem: ela não fica sem o que ler nem sem o que atualizar.
	e.set(t, e.Ana, withWorkspace(weekly))
	for name, change := range map[string]func(*blueprints.UpkeepRequest){
		"tirar o repositório": func(r *blueprints.UpkeepRequest) { r.RepoURL, r.Branch = "", "" },
		"tirar o workspace":   func(r *blueprints.UpkeepRequest) { r.Workspace = false },
	} {
		if err := ask(e.Ana, change); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.set(t, e.Ana, blueprints.UpkeepRequest{Test: true, RepoURL: upkeepRepo, Branch: "dev"})
	if _, err := e.Blueprints.StartRun(ctx, e.Ana, e.id, blueprints.RunRequest{Kind: cp.RunImage}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sem Dockerfile, não há imagem a refazer: %v", err)
	}

	// Ligada só para a imagem, quem não emprestou a conta não a leva ao workspace.
	admin := cp.User{ID: "adm", Name: "Adm", Role: cp.RoleAdmin}
	e.save(t, e.Ana, 0, withDockerfile, "FROM img:dev")
	e.answer(protocol.Trial{Passed: true})
	e.pass(t, 5)
	e.set(t, e.Ana, weekly)
	if err := ask(admin, func(*blueprints.UpkeepRequest) {}); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "conta de outra pessoa") {
		t.Errorf("a conta de outra pessoa: %v", err)
	}

	// O catálogo, sem workspace, não tem o que atualizar.
	d, err := e.Blueprints.Duplicate(ctx, e.Ana, "linux-claude")
	if err != nil {
		t.Fatal(err)
	}
	e.id = d.ID
	e.set(t, e.Ana, blueprints.UpkeepRequest{Test: true, RepoURL: upkeepRepo, Branch: "dev"})
	if _, err := e.Blueprints.StartRun(ctx, e.Ana, e.id, blueprints.RunRequest{Kind: cp.RunWorkspace}); !errors.Is(err, blueprints.ErrNoRefresh) {
		t.Errorf("sem workspace salvo: %v", err)
	}
	if _, err := e.Blueprints.SavedWorkspace(ctx, e.Ana, e.id); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sem workspace, sem tamanho: %v", err)
	}
}

func TestTamanhoDoWorkspaceSalvo(t *testing.T) {
	ctx, e := t.Context(), savedSetup(t)
	e.Prov.Fail["size"] = errors.New("fora do ar")
	if _, err := e.Blueprints.SavedWorkspace(ctx, e.Ana, e.id); err == nil {
		t.Fatal("a falha aparece")
	}
	e.Prov.Fail["size"], e.Prov.Instant = nil, true
	for range 2 {
		if got, err := e.Blueprints.SavedWorkspace(ctx, e.Ana, e.id); err != nil || got.Bytes != 3<<30 || !got.Shared {
			t.Fatalf("%+v %v", got, err)
		}
	}
	if n := len(e.calls("size")); n != 2 {
		t.Errorf("o tamanho não muda, e é medido uma vez: %d", n)
	}
	if _, err := e.Blueprints.SavedWorkspace(ctx, e.Bia, e.id); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("quem não edita: %v", err)
	}
	if _, err := e.Blueprints.SavedWorkspace(ctx, e.Ana, "nada"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("o que não existe: %v", err)
	}
	other := savedSetup(t)
	other.Prov.Gone[other.volume(t)] = true
	if _, err := other.Blueprints.SavedWorkspace(ctx, other.Ana, other.id); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("o volume que sumiu: %v", err)
	}
}

// O que tira a sandbox entre o teste e a cópia faz a rodada testar de novo, noutra.
func TestASandboxQueSaiAntesDaCopiaETrocada(t *testing.T) {
	for name, to := range map[string]cp.SandboxState{"caiu": cp.StateFailed, "cedeu a vaga": cp.StateDeleting} {
		t.Run(name, bubble(func(t *testing.T) {
			e := savedSetup(t)
			first := e.volume(t)
			e.refreshNow(t)
			for e.last(t).State != cp.RunSaving {
				e.pass(t, 1)
			}
			lost := e.trials(t)[0]
			if err := e.Store.UpdateSandbox(t.Context(), lost.ID, cp.StateRunning, to, lost.ProviderRef, "caiu"); err != nil {
				t.Fatal(err)
			}
			if e.pass(t, 1); e.last(t).State != cp.RunWaiting || len(e.copies()) != 0 {
				t.Fatalf("espera outra: %+v", e.last(t))
			}
			_ = e.Store.DeleteSandbox(t.Context(), lost.ID) // o fim da saída
			e.pass(t, 8)
			if run := e.last(t); run.State != cp.RunDone || e.volume(t) == first {
				t.Fatalf("terminou com outra: %+v", run)
			}
		}))
	}
}

// O teste que usa quase todo o prazo dele não tira o da cópia, e o dela também acaba.
func TestOPrazoDaCopiaEDela(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := savedSetup(t)
		first := e.volume(t)
		e.err = errors.New("relay fora do ar")
		e.refreshNow(t)
		e.pass(t, 3)
		time.Sleep(39 * time.Minute)
		e.err = nil
		if e.pass(t, 1); e.last(t).State != cp.RunSaving {
			t.Fatalf("%+v", e.last(t))
		}
		time.Sleep(5 * time.Minute)
		e.Prov.Hook = func(call string) {
			if strings.HasPrefix(call, "snapshot ") {
				time.Sleep(31 * time.Minute)
			}
		}
		e.Prov.Fail["snapshot"] = context.DeadlineExceeded
		e.pass(t, 4)
		if run := e.last(t); run.State != cp.RunFailed || !strings.Contains(run.Error, "passou de 30 minutos") {
			t.Fatalf("%+v", run)
		}
		e.leftNothing(t, first)
	})
}

// Quem apaga leu o workspace antigo, e a troca aconteceu antes de apagar: o novo também sai.
func TestApagarOBlueprintNoInstanteDaTroca(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := savedSetup(t)
		first := e.volume(t)
		e.refreshNow(t)
		e.db.Before = func(method string) {
			if method == "DeleteBlueprint" {
				e.db.Before = nil
				e.pass(t, 8)
			}
		}
		if err := e.Blueprints.Delete(t.Context(), e.Ana, e.id); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Hour)
		e.pass(t, 1)
		gone, copies := e.calls("delvol"), e.copies()
		if len(copies) != 1 || !slices.Contains(gone, copies[0]) || !slices.Contains(gone, first) {
			t.Fatalf("cópias %v, apagados %v", copies, gone)
		}
	})
}

// O banco que falha sempre depois da cópia não faz a plataforma copiar para sempre.
func TestACopiaTemUmLimiteDeTentativas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := savedSetup(t)
		first := e.volume(t)
		e.refreshNow(t)
		for e.last(t).State != cp.RunSaving {
			e.pass(t, 1)
		}
		e.pass(t, 1)
		e.db.Fail("FinishRun")
		for range 8 {
			_, _ = e.Blueprints.Round(t.Context())
			e.Svc.Wait()
		}
		if n := len(e.copies()); n != 3 {
			t.Fatalf("copiou %d vezes", n)
		}
		e.db.Fail()
		e.pass(t, 1)
		if run := e.last(t); run.State != cp.RunFailed || !strings.Contains(run.Error, "não conseguiu gravar") {
			t.Fatalf("%+v", run)
		}
		e.leftNothing(t, first)
	})
}

// O disco precisa caber duas vezes, e isso se confere antes de copiar a primeira.
func TestSemEspacoOTesteNemAbre(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := savedSetup(t)
		first := e.volume(t)
		e.Prov.Fail["create"] = fmt.Errorf("copiando o workspace do blueprint: %w", provider.ErrNoSpace)
		e.refreshNow(t)
		e.pass(t, 6)
		run := e.last(t)
		if run.State != cp.RunFailed || !strings.Contains(run.Error, "não há espaço em disco para o teste e a cópia nova") || run.Attempts != 0 {
			t.Fatalf("%+v", run)
		}
		e.leftNothing(t, first)
	})
}

// Ligada para a imagem, a atualização de um salvo que perdeu o Dockerfile não tem o que
// fazer até a pessoa confirmar o workspace.
func TestSemDockerfileAAtualizacaoPedeConfirmacao(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := savedSetup(t)
		e.save(t, e.Ana, 0, withDockerfile, "FROM img:dev")
		e.pass(t, 5)
		e.set(t, e.Ana, weekly)
		e.save(t, e.Ana, 1, onlyFiles, "")
		e.pass(t, 5)
		view := func() *blueprints.Paused {
			u, err := e.Blueprints.Upkeep(t.Context(), e.Ana, e.id)
			if err != nil {
				t.Fatal(err)
			}
			return u.Paused
		}
		if p := view(); p == nil || p.Reason != blueprints.PausedWorkspace {
			t.Fatalf("a tela diz na hora: %+v", p)
		}
		last := e.last(t).ID
		time.Sleep(8 * 24 * time.Hour)
		e.pass(t, 2)
		if e.last(t).ID != last || len(e.told) != 1 || !strings.Contains(e.told[0], "falta confirmar") {
			t.Fatalf("para e avisa uma vez: %v", e.told)
		}
		confirm := withWorkspace(weekly)
		confirm.Assume = true
		if u := e.set(t, e.Ana, confirm); u.Paused != nil || u.NextRunAt == nil || !u.Workspace {
			t.Fatalf("confirmada: %+v", u)
		}
		time.Sleep(8 * 24 * time.Hour)
		if e.pass(t, 8); e.last(t).Kind != cp.RunWorkspace || e.last(t).State != cp.RunDone {
			t.Fatalf("%+v", e.last(t))
		}
	})
}
