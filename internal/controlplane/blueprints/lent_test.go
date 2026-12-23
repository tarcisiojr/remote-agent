package blueprints_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/protocol"
)

const otherRepo = "https://gitlab.example.com/acme/segredos"

// pausedByFailures é a atualização parada por falhas seguidas, depois de outra pessoa mudar os arquivos.
func pausedByFailures(t *testing.T) *upkeepEnv {
	t.Helper()
	e := refreshSetup(t, nil)
	if ok, err := e.Store.PauseUpkeep(t.Context(), e.id, blueprints.PausedFailures); err != nil || !ok {
		t.Fatal(ok, err)
	}
	return e
}

func TestRetomarExigeOsArquivosEmVigor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, e := t.Context(), pausedByFailures(t)
		read := e.digest(t)
		if u, _ := e.Blueprints.Upkeep(ctx, e.Ana, e.id); u.Paused.Reason != blueprints.PausedFailures {
			t.Fatalf("com os mesmos arquivos, o motivo é a falha: %+v", u.Paused)
		}
		e.save(t, e.Admin, 1, withDockerfile, "FROM img:dev\nRUN true")
		e.pass(t, 4)
		u, err := e.Blueprints.Upkeep(ctx, e.Ana, e.id)
		if err != nil || u.Paused == nil || u.Paused.Reason != blueprints.PausedChanged {
			t.Fatalf("a mudança aparece, qualquer que seja o motivo da pausa: %+v %v", u.Paused, err)
		}
		if u.InForce == nil || u.InForce.Version != 2 || u.InForce.Dockerfile != "FROM img:dev\nRUN true" || u.InForce.Devcontainer != withDockerfile {
			t.Fatalf("a pessoa lê os que valem: %+v", u.InForce)
		}
		req := weekly
		req.Assume = true
		for _, digest := range []string{"", read} { // sem ler, e o que ela leu antes da edição
			req.FilesDigest = digest
			if _, err := e.Blueprints.SetUpkeep(ctx, e.Ana, e.id, req); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "versão 2") {
				t.Fatalf("resumo %q: %v", digest, err)
			}
		}
		if got := e.stored(t); got.PausedReason == "" || got.Approved != read {
			t.Fatalf("nada foi aceito: %+v", got)
		}
		req.FilesDigest = u.InForce.Digest
		if u, err := e.Blueprints.SetUpkeep(ctx, e.Ana, e.id, req); err != nil || u.Paused != nil {
			t.Fatalf("lidos, ela retoma: %+v %v", u.Paused, err)
		}
	})
}

func TestTrocarAContaNaoAceitaOsArquivos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, e := t.Context(), refreshSetup(t, nil)
		conn, err := e.Store.GetConnection(ctx, e.stored(t).ConnectionID)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Store.DeleteConnection(ctx, conn.ID); err != nil {
			t.Fatal(err)
		}
		time.Sleep(8 * 24 * time.Hour)
		if e.pass(t, 2); e.stored(t).PausedReason != blueprints.PausedAccount {
			t.Fatalf("%+v", e.stored(t))
		}
		e.save(t, e.Admin, 1, withDockerfile, "FROM img:dev\nRUN true")
		e.pass(t, 4)
		if u, _ := e.Blueprints.Upkeep(ctx, e.Ana, e.id); u.Paused.Reason != blueprints.PausedAccount {
			t.Fatalf("a conta vem antes: %+v", u.Paused)
		}
		conn.ID, conn.Name = "con-nova", "Nova"
		if err := e.Store.CreateConnection(ctx, conn, 10); err != nil {
			t.Fatal(err)
		}
		req := weekly
		req.ConnectionID = conn.ID
		if u := e.set(t, e.Ana, req); u.Paused == nil || u.Paused.Reason != blueprints.PausedChanged || u.ConnectionID != conn.ID {
			t.Fatalf("falta ler os arquivos: %+v", u)
		}
	})
}

func TestARodadaLeSoORepositorioComQueNasceu(t *testing.T) {
	ctx, e := t.Context(), upkeepSetup(t, nil)
	e.save(t, e.Admin, 0, onlyFiles, "")
	// Antes de a sandbox abrir, outra pessoa aponta o teste para outro lugar.
	e.set(t, e.Ana, blueprints.UpkeepRequest{Test: true, RepoURL: otherRepo})
	e.pass(t, 1)
	if list := e.trials(t); len(list) != 1 || list[0].RepoURL != upkeepRepo || list[0].Branch != "dev" || list[0].OwnerID != e.Admin.ID {
		t.Fatalf("a conta do Admin lê só o que ele viu: %+v", list)
	}
	e.answer(protocol.Trial{Passed: true})
	e.pass(t, 3)

	// Quem não escolheu o repositório diz qual viu; o de quem escolheu não precisa.
	update := func(user cp.User, repo string) error {
		_, _, err := e.Blueprints.Update(ctx, user, e.id, blueprints.UpdateRequest{Devcontainer: onlyFiles, BaseVersion: 1, TestRepo: repo})
		return err
	}
	now := func(kind string) error {
		_, err := e.Blueprints.StartRun(ctx, e.Admin, e.id, blueprints.RunRequest{Kind: kind, TestRepo: upkeepRepo})
		return err
	}
	for name, err := range map[string]error{
		"salvar sem ver": update(e.Admin, ""), "salvar com o antigo": update(e.Admin, upkeepRepo),
		"testar agora": now(cp.RunTest), "atualizar agora": now(cp.RunImage),
	} {
		if !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), otherRepo) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := update(e.Ana, ""); err != nil {
		t.Errorf("quem escolheu: %v", err)
	}
}

func TestDeixarDeEmprestarCancelaAAtualizacao(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(*testing.T, *upkeepEnv){
		"desligar": func(t *testing.T, e *upkeepEnv) {
			req := weekly
			req.Refresh = false
			e.set(t, e.Admin, req)
		},
		"assumir": func(t *testing.T, e *upkeepEnv) {
			req := weekly
			req.Assume = true
			e.set(t, e.Admin, req)
		},
		"trocar o repositório": func(t *testing.T, e *upkeepEnv) {
			req := weekly
			req.RepoURL = otherRepo
			e.set(t, e.Ana, req)
		},
	} {
		for _, passes := range []int{0, 1} { // à espera de abrir a sandbox e testando
			t.Run(name, bubble(func(t *testing.T) {
				e := refreshSetup(t, nil)
				e.answer(protocol.Trial{})
				time.Sleep(8 * 24 * time.Hour)
				if _, err := e.Blueprints.Round(ctx); err != nil {
					t.Fatal(err)
				}
				e.Svc.Wait()
				e.pass(t, passes)
				before := len(e.trials(t))
				change(t, e)
				if run := e.last(t); run.State != cp.RunCanceled || !strings.Contains(run.Error, "deixou de ser emprestada") {
					t.Fatalf("na hora: %+v", run)
				}
				e.answer(protocol.Trial{Passed: true})
				if e.pass(t, 3); before != passes || len(e.trials(t)) != 0 || e.detail(t).Version != 1 {
					t.Fatalf("nada mais roda com a conta: %d sandboxes antes, %+v", before, e.trials(t))
				}
			}))
		}
	}
	// Se o cancelamento falhou, ou a mudança chegou por outro caminho, a passada confere de novo.
	t.Run("antes de abrir a sandbox", bubble(func(t *testing.T) {
		e := refreshSetup(t, nil)
		time.Sleep(8 * 24 * time.Hour)
		if _, err := e.Blueprints.Round(ctx); err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		e.db.Fail("ActiveRuns", "FinishRun")
		req := weekly
		req.Refresh = false
		e.set(t, e.Ana, req) // a mudança vale mesmo assim
		e.db.Fail()
		specs := len(e.Prov.Specs)
		if e.pass(t, 2); e.last(t).State != cp.RunCanceled || len(e.Prov.Specs) != specs {
			t.Fatalf("%+v", e.last(t))
		}
	}))
	// A versão que perdeu a rodada não volta a rodar com a conta de quem desligou.
	t.Run("sem a rodada", bubble(func(t *testing.T) {
		e := refreshSetup(t, nil)
		time.Sleep(8 * 24 * time.Hour)
		e.pass(t, 5)
		req := weekly
		req.Refresh = false
		e.set(t, e.Ana, req)
		if ok, err := e.Store.SetVersionStatus(ctx, e.id, 2, cp.VersionReady, cp.VersionTesting); err != nil || !ok {
			t.Fatal(ok, err)
		}
		specs := len(e.Prov.Specs)
		if e.pass(t, 3); len(e.Prov.Specs) != specs || e.last(t).State != cp.RunCanceled {
			t.Fatalf("%+v", e.last(t))
		}
	}))
}

func TestASaidaDoTesteEscondeCredenciais(t *testing.T) {
	const token = "glpat-" + "abcdefghij" + "0123456789" // em partes: o portão procura segredos
	file := `{"name": "Com teste", "customizations": {"remote-agents": {"checks": ["curl https://ana:` + token + `@git.example.com"]}}}`
	for name, result := range map[string]protocol.Trial{
		"comando": {
			Step: protocol.TrialChecks, Command: "curl https://ana:" + token + "@git.example.com", ExitCode: 1,
			Output: "PRIVATE-TOKEN: " + token + "\nAuthorization: Bearer abcdefghijklmnopqrstuvwxyz\n", Commit: token,
		},
		"preparação": {Step: protocol.TrialPrepare, Error: "clone de https://ana:" + token + "@git.example.com falhou"},
	} {
		t.Run(name, func(t *testing.T) {
			e := upkeepSetup(t, nil)
			e.save(t, e.Ana, 0, file, "")
			e.answer(result)
			e.pass(t, 4)
			run := e.last(t)
			all := strings.Join(append(append(e.told, e.audited(t, "blueprint.test_failed")...), run.Log, run.Error, run.Commit), "\n")
			if run.State != cp.RunFailed || strings.Contains(all, token) || strings.Contains(all, "abcdefghijklmnop") || !strings.Contains(run.Log+run.Error, "***") {
				t.Fatalf("%s", all)
			}
		})
	}
}

func TestSoSeAceitaDaSandboxOQueSeReconhece(t *testing.T) {
	e := upkeepSetup(t, nil)
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.answer(protocol.Trial{
		Step: protocol.TrialChecks, Command: "clique em example.org", ExitCode: 1, Commit: "<b>x</b>",
		Output: strings.Repeat("a", protocol.MaxTrialOutput) + "fim",
	})
	e.pass(t, 4)
	run := e.last(t)
	if run.Commit != "" || strings.Contains(run.Error+strings.Join(e.told, ""), "example.org") || len(run.Log) != protocol.MaxTrialOutput || !strings.HasSuffix(run.Log, "fim") {
		t.Fatalf("%q %q %d", run.Commit, run.Error, len(run.Log))
	}
}

func TestQuemSoVeNaoLeORepositorioNaRecusa(t *testing.T) {
	e := upkeepSetup(t, nil)
	e.save(t, e.Ana, 0, onlyFiles, "")
	if err := e.Store.DeleteConnection(t.Context(), e.stored(t).ConnectionID); err != nil {
		t.Fatal(err)
	}
	e.pass(t, 1)
	run := e.last(t)
	seen, err := e.Blueprints.Run(t.Context(), e.Bia, e.id, run.ID)
	if err != nil || run.State != cp.RunFailed || run.Log == "" || seen.Log != "" || seen.Error != "a conta ou as regras não deixaram abrir a sandbox de teste" {
		t.Fatalf("quem edita lê o detalhe, e os outros, não: %+v %+v %v", run, seen, err)
	}
}

func TestQuemEsperaUmaVagaNaoSeguraAsOutras(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, e := t.Context(), refreshSetup(t, nil)
		first := e.id
		other, err := e.Blueprints.Duplicate(ctx, e.Admin, "linux-claude")
		if err != nil {
			t.Fatal(err)
		}
		e.id = other.ID
		read := func() blueprints.Detail {
			t.Helper()
			d, err := e.Blueprints.Detail(ctx, e.Admin, other.ID)
			if err != nil {
				t.Fatal(err)
			}
			return d
		}
		if _, err := e.Blueprints.SetUpkeep(ctx, e.Admin, e.id, blueprints.UpkeepRequest{Test: true}); err != nil {
			t.Fatal(err)
		}
		e.save(t, e.Admin, 0, withDockerfile, "FROM img:dev")
		e.pass(t, 4)
		u, err := e.Blueprints.Upkeep(ctx, e.Admin, e.id)
		if err != nil || u.InForce == nil {
			t.Fatal(u, err)
		}
		req := weekly
		req.RepoURL, req.Branch, req.FilesDigest = "", "", u.InForce.Digest
		if _, err := e.Blueprints.SetUpkeep(ctx, e.Admin, e.id, req); err != nil {
			t.Fatal(err)
		}
		// Com uma sandbox aberta, a Ana não tem vaga de sobra; o Admin, sim.
		limits := e.Svc.DefaultLimits()
		limits.RunningPerUser = 2
		if err := e.Svc.SetLimits(ctx, e.Admin, &limits); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Title: "Ocupa", Blueprint: "linux-claude"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(8 * 24 * time.Hour)
		e.pass(t, 10)
		if read().Version != 2 {
			t.Fatalf("a do Admin anda enquanto a da Ana espera: %+v", read().Versions[0])
		}
		e.id = first
		if e.last(t).State != cp.RunWaiting {
			t.Fatalf("a da Ana: %+v", e.last(t))
		}
		if moving, err := e.Blueprints.Round(ctx); err != nil || moving != 0 {
			t.Fatalf("à espera, a passada não acelera: %d %v", moving, err)
		}
	})
}

// between chama then uma vez, quando alguém lê a manutenção: depois de Update conferir as
// versões e antes de gravar a dele.
type between struct {
	cp.Store
	then func()
}

func (b *between) Upkeep(ctx context.Context, id string) (cp.Upkeep, error) {
	if then := b.then; then != nil {
		b.then = nil
		then()
	}
	return b.Store.Upkeep(ctx, id)
}

func TestDuasEdicoesNoMesmoInstante(t *testing.T) {
	ctx, e := t.Context(), upkeepSetup(t, nil)
	e.set(t, e.Ana, blueprints.UpkeepRequest{RepoURL: upkeepRepo, Branch: "dev"})
	store := &between{Store: e.Store}
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, SandboxImage: "img:dev", MaxPerUser: 5}, store, e.Builder, cptest.LiveAll{Store: e.Store}, nil)
	store.then = func() { e.save(t, e.Admin, 0, onlyFiles, "") }
	_, _, err := e.Blueprints.Update(ctx, e.Ana, e.id, blueprints.UpdateRequest{Devcontainer: withDockerfile, Dockerfile: "FROM img:dev", BaseVersion: 0})
	if d := e.detail(t); !errors.Is(err, cp.ErrConflict) || d.LatestVersion != 1 || d.Devcontainer != onlyFiles {
		t.Fatalf("a segunda não passa por cima da primeira: %v, versão %d", err, d.LatestVersion)
	}
}

func TestAprovarUmaMudancaDizORepositorioQueViu(t *testing.T) {
	ctx, e := t.Context(), upkeepSetup(t, nil)
	sb, err := e.Svc.CreateSandbox(ctx, e.Admin, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	p, _, err := e.Blueprints.ProposeChange(ctx, sb.ID, e.id, blueprints.UpdateRequest{Devcontainer: onlyFiles})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Blueprints.ApproveProposal(ctx, e.Admin, p.ID, ""); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), upkeepRepo) {
		t.Fatalf("sem ver o repositório: %v", err)
	}
	if _, err := e.Blueprints.ApproveProposal(ctx, e.Admin, p.ID, upkeepRepo); err != nil {
		t.Fatal(err)
	}
	if run := e.last(t); run.RepoURL != upkeepRepo || run.ResponsibleID != e.Admin.ID {
		t.Fatalf("%+v", run)
	}
}
