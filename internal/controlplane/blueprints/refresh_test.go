package blueprints_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

var weekly = blueprints.UpkeepRequest{
	Test: true, Refresh: true, Cron: " 0 3 * *  0", TimeZone: "America/Sao_Paulo", RepoURL: upkeepRepo, Branch: "dev",
}

// refreshSetup é upkeepSetup com a versão 1, construída e testada, em vigor, e a
// atualização semanal ligada pela Ana.
func refreshSetup(t *testing.T, change func(*blueprints.UpkeepRequest)) *upkeepEnv {
	t.Helper()
	e := upkeepSetup(t, nil)
	e.answer(protocol.Trial{Passed: true})
	e.save(t, e.Ana, 0, withDockerfile, "FROM img:dev")
	e.pass(t, 4)
	req := weekly
	if change != nil {
		change(&req)
	}
	if u := e.set(t, e.Ana, req); !u.Refresh || !u.Refreshable || u.NextRunAt == nil || strings.Contains(u.Cron, "  ") {
		t.Fatalf("ligada: %+v", u)
	}
	return e
}

// bubble roda o teste com o tempo simulado: esperar semanas não demora.
func bubble(f func(*testing.T)) func(*testing.T) {
	return func(t *testing.T) { synctest.Test(t, f) }
}

func (e *upkeepEnv) stored(t *testing.T) cp.Upkeep {
	t.Helper()
	u, err := e.Store.Upkeep(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAtualizarNaDataEscolhida(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fresh := false
		e := refreshSetup(t, nil)
		e.Builder.Build = func(r provider.BuildRequest, _ io.Writer) error { fresh = r.NoCache; return nil }
		if e.pass(t, 2); e.detail(t).LatestVersion != 1 {
			t.Fatal("antes da hora, nada acontece")
		}
		// Três semanas desligada: uma atualização só, e a data seguinte é no futuro.
		time.Sleep(22 * 24 * time.Hour)
		e.pass(t, 5)
		d, run := e.detail(t), e.last(t)
		if d.Version != 2 || !d.Versions[0].Automatic || d.Versions[0].Author != "Plataforma" || d.Versions[0].Dockerfile != "FROM img:dev" || !fresh {
			t.Fatalf("a versão automática: %+v (sem cache: %v)", d.Versions[0], fresh)
		}
		if run.Kind != cp.RunImage || run.Reason != cp.RunBySchedule || run.State != cp.RunDone || !slices.Contains(e.meter.runs, "image schedule done") || len(e.told) != 0 {
			t.Fatalf("rodada: %+v %v %v", run, e.meter.runs, e.told)
		}
		if next := e.stored(t).NextRunAt; !next.After(time.Now()) {
			t.Fatalf("próxima: %v", next)
		}
		if e.pass(t, 3); e.detail(t).LatestVersion != 2 {
			t.Fatal("as horas perdidas não se acumulam")
		}
		if a := e.audited(t, "blueprint.refresh"); !slices.Equal(a, []string{"Plataforma: versão 2, com a conta de Ana"}) {
			t.Errorf("auditoria: %q", a)
		}
		// Quem abriu o editor antes dela salva sem conflito: os arquivos são os mesmos.
		e.save(t, e.Ana, 1, withDockerfile, "FROM img:dev\nUSER dev")
		if e.pass(t, 4); e.detail(t).Version != 3 {
			t.Fatalf("salvar por cima da automática: %+v", e.last(t))
		}
		// A edição da própria responsável não precisa de outra confirmação.
		time.Sleep(8 * 24 * time.Hour)
		if e.pass(t, 5); e.detail(t).Version != 4 || e.stored(t).PausedReason != "" {
			t.Fatalf("depois da edição dela: %+v %+v", e.stored(t), e.last(t))
		}
	})
}

func TestSemDataAAtualizacaoSoAMarca(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := refreshSetup(t, nil)
		u := e.stored(t)
		u.NextRunAt = nil // como depois de restaurar um backup
		if err := e.Store.SaveUpkeep(t.Context(), u); err != nil {
			t.Fatal(err)
		}
		if e.pass(t, 2); e.stored(t).NextRunAt == nil || e.detail(t).LatestVersion != 1 {
			t.Fatalf("%+v", e.stored(t))
		}
	})
}

func TestUmaAtualizacaoPorVezNaInstalacao(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, e := t.Context(), refreshSetup(t, nil)
		other, err := e.Blueprints.Duplicate(ctx, e.Ana, "linux-claude")
		if err != nil {
			t.Fatal(err)
		}
		first := e.id
		e.id = other.ID
		e.set(t, e.Ana, blueprints.UpkeepRequest{Test: true})
		e.save(t, e.Ana, 0, withDockerfile, "FROM img:dev")
		e.pass(t, 4)
		e.set(t, e.Ana, weekly)
		time.Sleep(8 * 24 * time.Hour)
		images := func() (n int) {
			active, _ := e.Store.ActiveRuns(ctx)
			for _, r := range active {
				if r.Kind == cp.RunImage {
					n++
				}
			}
			return n
		}
		most := 0
		for range 12 {
			e.pass(t, 1)
			most = max(most, images())
		}
		second := e.detail(t).Version
		e.id = first
		if most != 1 || second != 2 || e.detail(t).Version != 2 {
			t.Fatalf("juntas: %d; versões %d e %d", most, e.detail(t).Version, second)
		}
	})
}

func TestUmaPessoaPassaNaFrenteDaAtualizacao(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(*upkeepEnv) error{
		"salvar": func(e *upkeepEnv) error {
			_, _, err := e.Blueprints.Update(ctx, e.Ana, e.id, blueprints.UpdateRequest{Devcontainer: withDockerfile, Dockerfile: "FROM img:dev\nUSER dev", BaseVersion: 1})
			return err
		},
		"restaurar": func(e *upkeepEnv) error { return e.Blueprints.Restore(ctx, e.Ana, e.id) },
	} {
		for _, passes := range []int{0, 1} { // construindo e testando
			t.Run(name, bubble(func(t *testing.T) {
				e := refreshSetup(t, nil)
				started, finish := make(chan struct{}, 1), make(chan struct{})
				e.Builder.Build = func(provider.BuildRequest, io.Writer) error {
					select {
					case started <- struct{}{}:
						<-finish
					default:
					}
					return nil
				}
				time.Sleep(8 * 24 * time.Hour)
				if _, err := e.Blueprints.Round(ctx); err != nil {
					t.Fatal(err)
				}
				<-started
				if passes > 0 {
					close(finish)
					e.pass(t, passes)
					if e.last(t).State != cp.RunTesting {
						t.Fatalf("deveria estar testando: %+v", e.last(t))
					}
				}
				if err := change(e); err != nil {
					t.Fatal(err)
				}
				if passes == 0 {
					close(finish)
				}
				e.pass(t, 5)
				d := e.detail(t)
				if !slices.Contains(e.meter.runs, "image schedule canceled") || len(e.told) != 0 || len(e.trials(t)) != 0 {
					t.Fatalf("cancelada, sem aviso: %v %v", e.meter.runs, e.told)
				}
				if name == "restaurar" {
					if d.LatestVersion != 0 {
						t.Fatalf("restaurada: %+v", d.Versions)
					}
					return
				}
				if d.Version != 3 || d.Versions[1].Status != cp.VersionFailed || !d.Versions[1].Automatic {
					t.Fatalf("a da pessoa vale: %+v", d.Versions)
				}
			}))
		}
	}
}

func TestAtualizacaoEsperaAVersaoDeUmaPessoa(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, e := t.Context(), refreshSetup(t, nil)
		e.answer(protocol.Trial{Step: protocol.TrialChecks, Command: "make", ExitCode: 1})
		e.save(t, e.Ana, 1, withDockerfile, "FROM img:dev\nUSER dev")
		e.pass(t, 4)
		time.Sleep(8 * 24 * time.Hour)
		e.pass(t, 2)
		run := e.last(t)
		if run.State != cp.RunSkipped || run.Kind != cp.RunImage || !strings.Contains(run.Error, "ainda não vale") || e.detail(t).LatestVersion != 2 {
			t.Fatalf("adiada: %+v", run)
		}
		if _, err := e.Blueprints.StartRun(ctx, e.Ana, e.id, blueprints.RunRequest{Kind: cp.RunImage}); !errors.Is(err, cp.ErrConflict) {
			t.Fatalf("nem a pedido: %v", err)
		}
	})
}

func TestAManutencaoPara(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*testing.T, *upkeepEnv)
		reason string
	}{
		"quem emprestava foi bloqueada": {func(t *testing.T, e *upkeepEnv) {
			if err := e.Store.SetUserAccess(t.Context(), e.Ana.ID, e.Ana.Role, true); err != nil {
				t.Fatal(err)
			}
		}, blueprints.PausedPerson},
		"ninguém empresta": {func(t *testing.T, e *upkeepEnv) {
			u := e.stored(t)
			u.ResponsibleID = ""
			_ = e.Store.SaveUpkeep(t.Context(), u)
		}, blueprints.PausedPerson},
		"quem emprestava saiu": {func(t *testing.T, e *upkeepEnv) {
			u := e.stored(t)
			u.ResponsibleID = "00000000-0000-0000-0000-0000000000ff"
			_ = e.Store.SaveUpkeep(t.Context(), u)
		}, blueprints.PausedPerson},
		"a conta saiu": {func(t *testing.T, e *upkeepEnv) {
			if err := e.Store.DeleteConnection(t.Context(), e.stored(t).ConnectionID); err != nil {
				t.Fatal(err)
			}
		}, blueprints.PausedAccount},
		"outra pessoa mudou os arquivos": {func(t *testing.T, e *upkeepEnv) {
			e.save(t, e.Admin, 1, withDockerfile, "FROM img:dev\nRUN true")
			e.pass(t, 4)
			if e.detail(t).Version != 2 {
				t.Fatalf("a edição vale: %+v", e.last(t))
			}
		}, blueprints.PausedChanged},
	} {
		t.Run(name, bubble(func(t *testing.T) {
			e := refreshSetup(t, nil)
			c.change(t, e)
			before := e.detail(t).LatestVersion
			time.Sleep(8 * 24 * time.Hour)
			e.pass(t, 3)
			u := e.stored(t)
			if u.PausedReason != c.reason || e.detail(t).LatestVersion != before || e.meter.paused != 1 {
				t.Fatalf("%+v", u)
			}
			if a := e.audited(t, "blueprint.upkeep_paused"); len(a) != 1 {
				t.Errorf("auditoria: %q", a)
			}
			if !slices.ContainsFunc(e.told, func(s string) bool { return strings.HasPrefix(s, e.Ana.ID+"|") && strings.Contains(s, "pararam") }) {
				t.Errorf("avisos: %q", e.told)
			}
			if len(e.told) > 2 {
				t.Errorf("um aviso por pessoa: %q", e.told)
			}
			// Quem edita assume com a própria conta, e ela volta a andar.
			req := weekly
			req.Assume = true
			got := e.set(t, e.Admin, req)
			if got.Paused != nil || got.NextRunAt == nil || !got.Responsible.Me {
				t.Fatalf("assumida: %+v", got)
			}
			time.Sleep(8 * 24 * time.Hour)
			if e.pass(t, 5); e.detail(t).Version != before+1 {
				t.Fatalf("depois de assumir: %+v %+v", e.stored(t), e.last(t))
			}
		}))
	}
}

func TestAResponsavelConfirmaOsArquivosDeOutraPessoa(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := refreshSetup(t, nil)
		e.save(t, e.Admin, 1, withDockerfile, "FROM img:dev\nRUN true")
		e.pass(t, 4)
		time.Sleep(8 * 24 * time.Hour)
		e.pass(t, 2)
		req := weekly
		req.Cron = "0 4 * * 0"
		u := e.set(t, e.Ana, req)
		if u.Paused == nil || u.Paused.Reason != blueprints.PausedChanged || u.Paused.Message == "" || u.NextRunAt != nil {
			t.Fatalf("mudar o horário não é confirmar: %+v", u)
		}
		req.Assume = true
		if u = e.set(t, e.Ana, req); u.Paused != nil || u.NextRunAt == nil {
			t.Fatalf("confirmada: %+v", u)
		}
		if a := strings.Join(e.audited(t, "blueprint.upkeep"), "\n"); !strings.Contains(a, "retomada") || !strings.Contains(a, "horário=0 4 * * 0 America/Sao_Paulo") {
			t.Errorf("auditoria: %q", a)
		}
	})
}

func TestTresFalhasSeguidasParam(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := refreshSetup(t, func(r *blueprints.UpkeepRequest) { r.Cron = "0 3 * * *" })
		e.answer(protocol.Trial{Step: protocol.TrialChecks, Command: "make", ExitCode: 1})
		day := func() {
			time.Sleep(24 * time.Hour)
			e.pass(t, 5)
		}
		day()
		day()
		// Uma que deu certo recomeça a conta, e a cancelada não entra nela.
		e.answer(protocol.Trial{Passed: true})
		day()
		e.answer(protocol.Trial{Step: protocol.TrialChecks, Command: "make", ExitCode: 1})
		day()
		day()
		if u := e.stored(t); u.PausedReason != "" {
			t.Fatalf("cedo demais: %+v", u)
		}
		if day(); e.stored(t).PausedReason != blueprints.PausedFailures {
			t.Fatalf("na terceira, para: %v", e.meter.runs)
		}
		latest := e.detail(t).LatestVersion
		if day(); e.detail(t).LatestVersion != latest {
			t.Fatal("parada, nada roda")
		}
	})
}

func TestAtualizarAgora(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, e := t.Context(), refreshSetup(t, nil)
		now := func(user cp.User) (cp.BlueprintRun, error) {
			return e.Blueprints.StartRun(ctx, user, e.id, blueprints.RunRequest{Kind: cp.RunImage, TestRepo: upkeepRepo})
		}
		if _, err := now(e.Bia); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("quem só vê: %v", err)
		}
		run, err := now(e.Admin)
		if err != nil || run.Kind != cp.RunImage || run.Reason != cp.RunByHand || run.Version != 2 {
			t.Fatalf("%+v %v", run, err)
		}
		if _, err := now(e.Admin); !errors.Is(err, cp.ErrConflict) {
			t.Fatalf("uma por vez: %v", err)
		}
		e.pass(t, 1)
		if list := e.trials(t); len(list) != 1 || list[0].OwnerID != e.Admin.ID {
			t.Fatalf("a vaga é de quem pediu: %+v", list)
		}
		if e.pass(t, 3); e.detail(t).Version != 2 || !e.detail(t).Versions[0].Automatic {
			t.Fatalf("%+v", e.last(t))
		}
		if a := e.audited(t, "blueprint.refresh"); !slices.Equal(a, []string{e.Admin.Name + ": versão 2"}) {
			t.Errorf("auditoria: %q", a)
		}
		// Cancelada no teste, ela não fica como algo a corrigir.
		if _, err = now(e.Ana); err != nil {
			t.Fatal(err)
		}
		e.pass(t, 1)
		if err := e.Blueprints.CancelRun(ctx, e.Ana, e.id, e.last(t).ID); err != nil {
			t.Fatal(err)
		}
		if d := e.detail(t); d.Version != 2 || d.Versions[0].Status != cp.VersionFailed {
			t.Fatalf("cancelada: %+v", d.Versions[0])
		}
		// Sem edição com Dockerfile não há o que refazer.
		if err := e.Blueprints.Restore(ctx, e.Ana, e.id); err != nil {
			t.Fatal(err)
		}
		if _, err := now(e.Ana); !errors.Is(err, blueprints.ErrNoRefresh) {
			t.Fatalf("a original: %v", err)
		}
		time.Sleep(8 * 24 * time.Hour)
		if e.pass(t, 2); e.detail(t).LatestVersion != 0 || e.stored(t).PausedReason != "" {
			t.Fatalf("na data, nada acontece: %+v", e.stored(t))
		}
	})
}

func TestEscolherAAtualizacao(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, e := t.Context(), refreshSetup(t, nil)
		try := func(user cp.User, change func(*blueprints.UpkeepRequest)) (blueprints.Upkeep, error) {
			req := weekly
			req.FilesDigest = e.digest(t)
			change(&req)
			return e.Blueprints.SetUpkeep(ctx, user, e.id, req)
		}
		for name, change := range map[string]func(*blueprints.UpkeepRequest){
			"sem o teste":         func(r *blueprints.UpkeepRequest) { r.Test = false },
			"de hora em hora":     func(r *blueprints.UpkeepRequest) { r.Cron = "0 * * * *" },
			"duas vezes por dia":  func(r *blueprints.UpkeepRequest) { r.Cron = "0 3,15 * * *" },
			"sem periodicidade":   func(r *blueprints.UpkeepRequest) { r.Cron = "" },
			"fuso que não existe": func(r *blueprints.UpkeepRequest) { r.TimeZone = "Marte/Olimpo" },
		} {
			if _, err := try(e.Ana, change); !errors.Is(err, cp.ErrInvalidInput) {
				t.Errorf("%s: %v", name, err)
			}
		}
		// Quem edita muda o horário e desliga; ligar com a conta de outra pessoa, não.
		if u, err := try(e.Admin, func(r *blueprints.UpkeepRequest) { r.OnFix = true }); err != nil || !u.OnFix || u.Responsible.Me {
			t.Fatalf("outra pessoa: %+v %v", u, err)
		}
		off := func(r *blueprints.UpkeepRequest) { r.Refresh = false }
		if u, err := try(e.Admin, off); err != nil || u.Refresh || u.OnFix || u.NextRunAt != nil || u.Cron == "" {
			t.Fatalf("desligar guarda o horário: %+v %v", u, err)
		}
		if _, err := try(e.Admin, func(*blueprints.UpkeepRequest) {}); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "assuma") {
			t.Fatalf("ligar com a conta da Ana: %v", err)
		}
		// Ligar confere a conta de novo.
		if err := e.Store.DeleteConnection(ctx, e.stored(t).ConnectionID); err != nil {
			t.Fatal(err)
		}
		if _, err := try(e.Ana, func(r *blueprints.UpkeepRequest) { r.ConnectionID = e.stored(t).ConnectionID }); err == nil {
			t.Fatal("a conta não existe mais")
		}
	})
}

func TestAtualizacaoComOBancoForaDoAr(t *testing.T) {
	for _, method := range []string{"ListUpkeep", "AdvanceUpkeep", "ListBlueprints", "ListBlueprintVersions", "GetUser", "ListRuns", "StartRun"} {
		t.Run(method, bubble(func(t *testing.T) {
			e := refreshSetup(t, nil)
			time.Sleep(8 * 24 * time.Hour)
			due := *e.stored(t).NextRunAt
			e.db.Fail(method)
			if _, err := e.Blueprints.Round(t.Context()); !errors.Is(err, storetest.ErrInjected) {
				t.Fatalf("a falha precisa aparecer: %v", err)
			}
			e.db.Fail()
			if next := e.stored(t).NextRunAt; !next.Equal(due) {
				t.Fatalf("a vez não se perde: %v", next)
			}
			if e.pass(t, 5); e.detail(t).Version != 2 {
				t.Fatalf("depois ela acontece: %+v", e.last(t))
			}
		}))
	}
	t.Run("PauseUpkeep", bubble(func(t *testing.T) {
		e := refreshSetup(t, nil)
		_ = e.Store.SetUserAccess(t.Context(), e.Ana.ID, e.Ana.Role, true)
		time.Sleep(8 * 24 * time.Hour)
		e.db.Fail("PauseUpkeep")
		if _, err := e.Blueprints.Round(t.Context()); !errors.Is(err, storetest.ErrInjected) {
			t.Fatal(err)
		}
		e.db.Fail()
		if e.pass(t, 1); e.stored(t).PausedReason != blueprints.PausedPerson {
			t.Fatalf("na volta seguinte, para: %+v", e.stored(t))
		}
	}))
}

func TestAtualizacaoDoQueSaiuDoCatalogo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := upkeepSetup(t, nil)
		past := time.Now().Add(-time.Hour)
		for _, u := range []cp.Upkeep{
			{BlueprintID: "saiu", Test: true, Refresh: true, Cron: "0 3 * * 0", TimeZone: "UTC", NextRunAt: &past},
			{BlueprintID: "saiu-tambem", Test: true, Refresh: true, OnFix: true, Cron: "0 3 28 * *", TimeZone: "UTC", NextRunAt: new(time.Now().Add(time.Hour))},
		} {
			if err := e.Store.SaveUpkeep(t.Context(), u); err != nil {
				t.Fatal(err)
			}
		}
		if e.pass(t, 2); len(e.told) != 0 || len(e.meter.runs) != 0 {
			t.Fatalf("nada a fazer: %q %v", e.told, e.meter.runs)
		}
		// Uma periodicidade que deixou de ser aceita aparece como falha da rotina.
		if err := e.Store.SaveUpkeep(t.Context(), cp.Upkeep{BlueprintID: "saiu", Test: true, Refresh: true, Cron: "x", TimeZone: "UTC"}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Blueprints.Round(t.Context()); !errors.Is(err, cp.ErrInvalidInput) {
			t.Fatal(err)
		}
	})
}

func TestAtualizacaoSemQuemConstrua(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := refreshSetup(t, nil)
		e.db.Fail("SaveUpkeep")
		if _, err := e.Blueprints.SetUpkeep(t.Context(), e.Ana, e.id, weekly); !errors.Is(err, storetest.ErrInjected) {
			t.Fatal(err)
		}
		e.db.Fail()
		// A instalação passou a um provedor que não constrói imagens.
		e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, SandboxImage: "img:dev", MaxPerUser: 5}, e.db, e.Prov, cptest.LiveAll{Store: e.Store}, nil)
		e.Blueprints.UseMeter(e.meter)
		time.Sleep(8 * 24 * time.Hour)
		if e.pass(t, 1); e.last(t).State != cp.RunSkipped || !strings.Contains(e.last(t).Error, "não constrói imagens") {
			t.Fatalf("%+v", e.last(t))
		}
	})
}

func TestOutraContaRetomaAAtualizacao(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := refreshSetup(t, nil)
		conn, err := e.Store.GetConnection(t.Context(), e.stored(t).ConnectionID)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Store.DeleteConnection(t.Context(), conn.ID); err != nil {
			t.Fatal(err)
		}
		time.Sleep(8 * 24 * time.Hour)
		if e.pass(t, 2); e.stored(t).PausedReason != blueprints.PausedAccount {
			t.Fatalf("sem a conta, para: %+v", e.stored(t))
		}
		old := conn.ID
		conn.ID, conn.Name = "con-nova", "Nova"
		if err := e.Store.CreateConnection(t.Context(), conn, 10); err != nil {
			t.Fatal(err)
		}
		req := weekly
		req.ConnectionID = conn.ID
		if u := e.set(t, e.Ana, req); u.Paused != nil || u.NextRunAt == nil || u.ConnectionID != conn.ID || u.ConnectionID == old {
			t.Fatalf("com outra conta, segue: %+v", u)
		}
	})
}

func TestARodadaDeUmaVersaoQueSumiuEncerra(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := upkeepSetup(t, nil)
		e.save(t, e.Ana, 0, onlyFiles, "")
		if err := e.Store.DeleteBlueprintVersions(t.Context(), e.id); err != nil {
			t.Fatal(err)
		}
		if e.pass(t, 1); e.last(t).State != cp.RunCanceled || e.last(t).Error != "a versão não existe mais" || len(e.trials(t)) != 0 {
			t.Fatalf("%+v", e.last(t))
		}
	})
}

// Refeita com o mesmo conteúdo, a imagem nova tem o digest da antiga: apagar pela versão
// que saiu, ou pela que o teste reprovou, levaria junto a que vale. As antigas saem quando
// o conteúdo muda.
func TestAtualizacaoComOMesmoConteudo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := refreshSetup(t, nil)
		content := "a"
		e.Builder.Content = func(provider.BuildRequest) string { return content }
		exists := func(image string) bool {
			_, err := e.Builder.ResolveImage(t.Context(), image)
			return err == nil
		}
		old := e.detail(t).Versions[0].Image
		for _, step := range []struct {
			content string
			passed  bool
		}{{"a", true}, {"a", false}, {"a", true}, {"b", true}} {
			content = step.content
			e.answer(protocol.Trial{Passed: step.passed})
			time.Sleep(8 * 24 * time.Hour)
			e.pass(t, 5)
			now, err := e.Blueprints.ByID(t.Context(), e.id)
			if err != nil || !exists(now.Image) || (now.Image != old) != step.passed {
				t.Fatalf("%+v: a versão em vigor perdeu a imagem: %+v %v", step, now, err)
			}
			old = now.Image
		}
		d := e.detail(t)
		if d.LatestVersion != 5 {
			t.Fatalf("última versão: %d", d.LatestVersion)
		}
		for _, v := range d.Versions {
			if exists(v.Image) != (v.Version == d.Version) {
				t.Errorf("versão %d, %s: a imagem existe: %v", v.Version, v.Status, exists(v.Image))
			}
		}
	})
}

// atStart chama then uma vez, logo antes de gravar uma versão com a rodada dela.
type atStart struct {
	cp.Store
	then func()
}

func (s *atStart) StartRun(ctx context.Context, run cp.BlueprintRun, v *cp.BlueprintVersion) error {
	if then := s.then; then != nil {
		s.then = nil
		then()
	}
	return s.Store.StartRun(ctx, run, v)
}

// Com o teste ligado, a imagem de outro blueprint também só vale depois de conferida.
func TestTestarUmaImagemQueSaiNoMeio(t *testing.T) {
	ctx, e := t.Context(), upkeepSetup(t, nil)
	e.answer(protocol.Trial{Passed: true})
	origin, err := e.Blueprints.Duplicate(ctx, e.Ana, "linux-claude")
	if err != nil {
		t.Fatal(err)
	}
	build := func(base int) string {
		v, _, err := e.Blueprints.Update(ctx, e.Ana, origin.ID, blueprints.UpdateRequest{Devcontainer: withDockerfile, Dockerfile: "FROM img:dev", BaseVersion: base})
		if err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		return v.Image
	}
	choose := func(image string, base int) error {
		_, _, err := e.Blueprints.Update(ctx, e.Ana, e.id, blueprints.UpdateRequest{Devcontainer: `{"name":"Dev","image":"` + image + `"}`, BaseVersion: base, TestRepo: upkeepRepo})
		return err
	}
	image := build(0)
	e.db.Store = &atStart{Store: e.db.Store, then: func() { build(1) }}
	if err := choose(image, 0); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "tente de novo") {
		t.Fatalf("quem salva precisa saber: %v", err)
	}
	if e.pass(t, 2); e.detail(t).Version != 0 || e.last(t).State != cp.RunFailed || len(e.trials(t)) != 0 {
		t.Fatalf("sem a imagem, nada é testado: %+v", e.last(t))
	}
	now, err := e.Blueprints.ByID(ctx, origin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := choose(now.Image, 1); err != nil {
		t.Fatal(err)
	}
	if e.detail(t).Version != 0 {
		t.Fatal("conferida, ela ainda espera o teste")
	}
	if e.pass(t, 4); e.detail(t).Version != 2 {
		t.Fatalf("depois do teste: %+v", e.last(t))
	}
}

func TestVersoesAutomaticasAntigasSaem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := refreshSetup(t, nil)
		again := func() {
			t.Helper()
			if _, err := e.Blueprints.StartRun(t.Context(), e.Ana, e.id, blueprints.RunRequest{Kind: cp.RunImage}); err != nil {
				t.Fatal(err)
			}
			e.pass(t, 4)
		}
		again()
		// Uma sandbox nasceu da versão 2 e segura a imagem dela.
		held, err := e.Svc.CreateSandbox(t.Context(), e.Bia, cp.CreateSandboxRequest{Blueprint: e.id})
		if err != nil {
			t.Fatal(err)
		}
		e.db.Fail("DeleteAutomaticVersions")
		for range 21 {
			again()
		}
		if n := len(e.numbers(t)); n != 23 {
			t.Fatalf("sem o banco, ficam todas: %d", n)
		}
		e.db.Fail()
		again()
		// As 20 mais novas, a que a Ana salvou e a que a sandbox usa.
		if got := e.numbers(t); len(got) != 22 || got[0] != 24 || got[19] != 5 || got[20] != 2 || got[21] != 1 {
			t.Fatalf("ficaram: %v", got)
		}
		if err := e.Svc.Delete(t.Context(), e.Bia, held.ID); err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		again()
		if got := e.numbers(t); len(got) != 21 || got[20] != 1 {
			t.Fatalf("sem a sandbox, a versão 2 também sai: %v", got)
		}
	})
}

// numbers são as versões guardadas, da mais nova para a mais antiga.
func (e *upkeepEnv) numbers(t *testing.T) (out []int) {
	t.Helper()
	list, err := e.Store.ListBlueprintVersions(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range list {
		out = append(out, v.Version)
	}
	return out
}
