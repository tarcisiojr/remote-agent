package automation_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// O quadro de um gatilho que age com a conta de robô do time.

type robotBoard struct {
	*flowEnv
	db   *storetest.Faulty
	told *notices
}

// robotBoards roda o caso nos dois servidores. A Ana tem a conta pessoal ana.
func robotBoards(t *testing.T, run func(t *testing.T, f robotBoard)) {
	for _, repo := range []string{labRepo, hubRepo} {
		t.Run(repo, func(t *testing.T) {
			a, db, told := robotTeam(t)
			personalOf(t, a, strings.TrimSuffix(repo, "/acme/api"), "ana")
			a.Commenter.SetBoard(colOther, colQueue, colWorking, colWaiting, colReview, colDone, colFailed)
			tr, secret := robotTrigger(t, a, repo, "caio")
			a.Commenter.KeepsClosed = tr.Provider == cp.ProviderGitHub
			f := &flowEnv{AutoEnv: a, t: t, trigger: tr, secret: secret, now: time.Now(), project: "acme/api"}
			f.save(automation.FlowRequest{BoardID: "1", Stages: allStages})
			run(t, robotBoard{f, db, told})
		})
	}
}

// anyMover deixa quem move cartões comandar o agente.
func (f robotBoard) anyMover() {
	f.t.Helper()
	org, err := f.Store.Organization(context.Background())
	org.Policy.BoardMovers = true
	ok(f.t, err, f.Store.SetOrganization(context.Background(), org))
	f.save(automation.FlowRequest{BoardID: "1", Stages: allStages, AnyMover: true})
}

func (f robotBoard) requester(iid int) string {
	f.t.Helper()
	by, err := f.Store.TaskRequester(context.Background(), f.task(iid).ID)
	ok(f.t, err)
	return by
}

func TestQuadroComORoboObedeceAPessoasENaoAoRobo(t *testing.T) {
	robotBoards(t, func(t *testing.T, f robotBoard) {
		for i, who := range []string{"ana", "caio"} {
			f.drag(7+i, colQueue, who)
			if got := f.requester(7 + i); got != who {
				t.Errorf("a pedido de %q, esperado %q", got, who)
			}
		}
		f.at(7, colWorking, cp.TaskRunning)
		f.openChange(7)
		before, inputs := f.lastEvent(), len(f.Sessions.Inputs)
		for _, anyone := range []bool{false, true} {
			if anyone {
				f.anyMover()
			}
			// O robô move os cartões de todos os gatilhos que o usam.
			f.drag(9, colOther, "acme-bot")
			f.drag(9, colQueue, "Acme-Bot")
			f.noTask(9)
			f.drag(7, colOther, "ana")
			before = f.lastEvent()
			f.drag(7, colQueue, "acme-bot")
			f.drag(7, colDone, "acme-bot")
			if got := f.task(7); got.State != cp.TaskRunning || len(f.Sessions.Inputs) != inputs || f.lastEvent() != before {
				t.Errorf("o robô comandou (todos movem: %v): %+v %v %q", anyone, got, f.Sessions.Inputs[inputs:], f.lastEvent())
			}
		}
		// Com todos que movem, vale a pessoa, e o nome dela é o que fica.
		f.drag(7, colQueue, "dora")
		if got := f.requester(7); got != "dora" || len(f.Sessions.Inputs) != inputs+1 {
			t.Errorf("a pedido de %q: %v", got, f.Sessions.Inputs)
		}
	})
}

// Se o servidor não diz quem moveu, ninguém leva o nome: nem quem escreveu a
// issue, nem quem pediu da outra vez.
func TestMovimentoSemAutorNaoDaNomeAoPedido(t *testing.T) {
	a := func(t *testing.T, f robotBoard) {
		if f.trigger.Provider != cp.ProviderGitHub {
			t.Skip("o GitLab sempre diz")
		}
		f.Commenter.Opener = "ana"
		f.drag(7, colQueue, "")
		f.at(7, colWorking, cp.TaskRunning)
		if got := f.requester(7); got != "" {
			t.Errorf("ao abrir, a pedido de %q", got)
		}
		f.openChange(7)
		f.drag(7, colQueue, "caio")
		if got := f.requester(7); got != "caio" {
			t.Errorf("retomada, a pedido de %q", got)
		}
		f.openChange(7)
		f.drag(7, colOther, "")
		f.drag(7, colQueue, "")
		if got := f.requester(7); got != "" {
			t.Errorf("de novo, a pedido de %q", got)
		}
		// A issue que o robô escreveu não vira ordem, nem onde todos movem.
		f.anyMover()
		f.Commenter.Opener = "acme-bot"
		if out := f.drag(8, colQueue, ""); !strings.Contains(out, "não pode acionar") {
			t.Error(out)
		}
		f.noTask(8)
	}
	robotBoards(t, a)
}

// Os cartões que já estavam na fila começam a pedido de quem ligou o quadro, e
// quem escreveu cada issue não aparece como quem pediu.
func TestCartoesAntigosComORobo(t *testing.T) {
	robotBoards(t, func(t *testing.T, f robotBoard) {
		f.Commenter.Drag(7, colQueue, "visitante")
		f.save(automation.FlowRequest{BoardID: "1", Stages: allStages, StartQueued: true})
		if got := f.requester(7); got != "" {
			t.Errorf("a pedido de %q", got)
		}
	})
}

// Um liberado comanda o gatilho, mas o quadro com o robô também pede que o dono
// tenha uma conta no servidor.
func TestQuadroComORoboPedeAContaPessoalDoDono(t *testing.T) {
	ctx := context.Background()
	robotBoards(t, func(t *testing.T, f robotBoard) {
		f.drag(7, colQueue, "ana")
		ok(t, f.Store.DeleteConnection(ctx, "minha-ana"))
		f.drag(8, colQueue, "caio")
		f.noTask(8)
		const why = "o dono do gatilho precisa de uma conta pessoal"
		if tr := f.saved(); !strings.Contains(tr.FlowError+tr.LastEvent, why) {
			t.Errorf("sem o motivo: %q %q", tr.FlowError, tr.LastEvent)
		}
		if f.told.about(why) != 1 {
			t.Errorf("avisos: %v", f.told.got)
		}
		moves := len(f.Commenter.Placed())
		f.openChange(7)
		if len(f.Commenter.Placed()) != moves {
			t.Error("o robô continuou movendo cartões")
		}
		req := automation.FlowRequest{BoardID: "1", Stages: allStages}
		_, list := f.Auto.FlowBoards(ctx, f.Ana, f.trigger.ID)
		_, check := f.Auto.CheckFlow(ctx, f.Ana, f.trigger.ID, req)
		_, set := f.Auto.SetFlow(ctx, f.Ana, f.trigger.ID, req)
		for name, err := range map[string]error{"listar": list, "conferir": check, "ligar": set} {
			if reasonOf(err) != cp.AccountUncommanded {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
}

// A conta é conferida a cada uso: perdida, nada é lido nem movido, e a pessoal
// não entra no lugar.
func TestQuadroParaComAContaDoTimePerdida(t *testing.T) {
	probe, _, _ := robotTeam(t)
	for name := range losses(probe) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			a, _, _ := robotTeam(t)
			personalOf(t, a, "https://gitlab.com", "ana")
			a.Commenter.SetBoard(colOther, colQueue, colWorking, colWaiting, colReview, colDone, colFailed)
			tr, secret := robotTrigger(t, a, labRepo)
			f := &flowEnv{AutoEnv: a, t: t, trigger: tr, secret: secret, now: time.Now(), project: "acme/api"}
			f.save(automation.FlowRequest{BoardID: "1", Stages: allStages})
			f.drag(7, colQueue, "ana")
			ok(t, losses(a)[name]())
			moves := len(f.Commenter.Placed())
			if out := f.drag(8, colQueue, "ana"); !strings.HasPrefix(out, "não tratado: ") {
				t.Error(out)
			}
			f.noTask(8)
			f.openChange(7)
			if got := f.Commenter.Placed(); len(got) != moves {
				t.Errorf("movido sem a conta: %v", got[moves:])
			}
			if got := f.saved(); got.ConnectionID != "bot" && got.ConnectionID != "" {
				t.Errorf("passou para %q", got.ConnectionID)
			}
			owner, err := a.Store.GetUser(ctx, a.Ana.ID)
			ok(t, err)
			if _, err := a.Auto.FlowBoards(ctx, owner, tr.ID); err == nil {
				t.Error("os quadros ainda são lidos")
			}
		})
	}
}

func TestQuadroSemGravarQuemPediu(t *testing.T) {
	robotBoards(t, func(t *testing.T, f robotBoard) {
		f.drag(7, colQueue, "ana")
		f.openChange(7)
		inputs := slices.Clone(f.Sessions.Inputs)
		f.db.Fail("SetTaskAsk")
		from := f.Commenter.Column(7)
		f.Commenter.Drag(7, colQueue, "caio")
		if f.trigger.Provider == cp.ProviderGitHub {
			f.poll()
		} else if _, err := f.Auto.ReceiveRepo(context.Background(), cp.ProviderGitLab, f.trigger.ID, gitlabHeader(f.secret), []byte(strings.ReplaceAll(hookBody(7, from, colQueue, "caio"), "grupo/api", f.project))); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%v", err)
		}
		if !slices.Equal(f.Sessions.Inputs, inputs) {
			t.Errorf("chegou ao agente: %v", f.Sessions.Inputs)
		}
	})
}

// Num gatilho com a conta da pessoa, o robô do time também não comanda: ele move
// os cartões a mando de outro gatilho no mesmo quadro.
func TestORoboNaoComandaOQuadroDeUmGatilhoPessoal(t *testing.T) {
	robotBoards(t, func(t *testing.T, f robotBoard) {
		ctx, tr := context.Background(), f.saved()
		ok(t, f.Store.SetTriggerConnection(ctx, tr.ID, tr.ConnectionID, "minha-ana"), f.Store.SetTriggerUsers(ctx, tr.ID, []string{"caio", "acme-bot"}))
		f.anyMover()
		f.drag(7, colQueue, "Acme-Bot")
		f.noTask(7)
		for i, who := range []string{"ana", "caio", "dora"} {
			f.drag(8+i, colQueue, who)
			if got := f.requester(8 + i); got != who {
				t.Errorf("a pedido de %q, esperado %q", got, who)
			}
		}
		accounts := cp.NewAccounts(f.db, tokens{}, cptest.SCM(f.Commenter))
		states, err := accounts.TriggerStates(ctx, []cp.Trigger{f.saved()})
		ok(t, err)
		if got := states[0]; got.TeamAccount != "" || !slices.Equal(got.Commanders.Ignored, []string{"acme-bot"}) {
			t.Errorf("situação: %+v", got)
		}
		f.db.Fail("TeamConnections")
		if _, err := accounts.Commanders(ctx, tr, cp.Connection{Provider: tr.Provider, BaseURL: tr.RepoURL, Username: "ana"}); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("sem saber quem é robô: %v", err)
		}
		f.db.Fail("AppRobots")
		for _, account := range []cp.Connection{{Provider: tr.Provider, BaseURL: tr.RepoURL, Username: "ana"}, {TeamID: "web", Provider: tr.Provider, BaseURL: tr.RepoURL, Username: "acme-bot"}} {
			if _, err := accounts.Commanders(ctx, tr, account); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("sem saber quais são os Apps: %v", err)
			}
		}
	})
}

// Quem cadastrou a mesma conta como pessoal continua comandando por ela.
func TestAContaPessoalIgualADoTimeComanda(t *testing.T) {
	a, _, _ := robotTeam(t)
	tr, _ := robotTrigger(t, a, labRepo, "caio")
	who, err := cp.NewAccounts(a.Store, tokens{}, cptest.SCM(a.Commenter)).Commanders(context.Background(), tr, cp.Connection{Provider: tr.Provider, BaseURL: "https://gitlab.com", Username: "acme-bot"})
	ok(t, err)
	if !who.Allows("acme-bot") || who.IsRobot("acme-bot") {
		t.Errorf("%+v", who)
	}
}

// O App instalado escreve em vários times: ele não comanda nem o gatilho de outro time, nem
// o de uma pessoa sem time, mesmo que alguém o tenha liberado.
func TestOAppInstaladoNaoComandaNinguem(t *testing.T) {
	a, _, _ := robotTeam(t)
	ctx := context.Background()
	const hub, robot = "https://github.com", "acme-agentes[bot]"
	ok(t, a.Store.CreateConnection(ctx, cp.Connection{
		ID: "app", TeamID: "dados", Name: "App", Provider: cp.ProviderGitHub, BaseURL: hub, Username: robot,
		Auth: cp.AuthInstallation, AppID: "app-hub", InstallationID: 77, Repositories: cp.RepoRule{Only: []string{"github.com/acme/api"}},
	}, 0))
	accounts := cp.NewAccounts(a.Store, tokens{}, cptest.SCM(a.Commenter))
	for name, team := range map[string]string{"outro time": "web", "sem time": ""} {
		tr := cp.Trigger{OwnerID: a.Ana.ID, TeamID: team, Provider: cp.ProviderGitHub, RepoURL: hub + "/acme/api", AllowedUsers: []string{robot, "caio"}}
		who, err := accounts.Commanders(ctx, tr, cp.Connection{Provider: cp.ProviderGitHub, BaseURL: hub, Username: "ana"})
		ok(t, err)
		if who.Allows(robot) || !who.IsRobot(robot) || !who.Allows("caio") || !who.Allows("ana") {
			t.Errorf("%s: %+v", name, who)
		}
	}
}

// Na tela, o gatilho diz que a conta do time parou, e por quê.
func TestGatilhoDizQueAContaDoTimeParou(t *testing.T) {
	a, _, _ := robotTeam(t)
	ctx := context.Background()
	ok(t, a.Store.CreateConnection(ctx, cp.Connection{
		ID: "app", TeamID: "web", Name: "App", Provider: cp.ProviderGitHub, BaseURL: "https://github.com", Username: "acme-agentes[bot]",
		Auth: cp.AuthInstallation, AppID: "app-hub", InstallationID: 77, Repositories: cp.RepoRule{Only: []string{"github.com/acme/api"}},
	}, 0))
	tr := cp.Trigger{ID: "trg", OwnerID: a.Ana.ID, TeamID: "web", ConnectionID: "app", Provider: cp.ProviderGitHub, RepoURL: "https://github.com/acme/api", AllowedUsers: []string{"caio"}}
	accounts := cp.NewAccounts(a.Store, tokens{}, cptest.SCM(a.Commenter))
	for reason, want := range map[string]string{
		cp.ReconnectSuspended: "suspensa", cp.ReconnectRemoved: "desinstalado", cp.ReconnectRenamed: "mudou de nome",
		cp.ReconnectAppGone: "apagada", cp.ReconnectRestored: "backup", "outro": "não vale mais",
	} {
		c, err := a.Store.GetConnection(ctx, "app")
		ok(t, err)
		next := c
		next.Reconnect = reason
		ok(t, a.Store.UpdateConnection(ctx, c, next))
		states, err := accounts.TriggerStates(ctx, []cp.Trigger{tr})
		ok(t, err)
		if got := states[0]; got.TeamAccount != "acme-agentes[bot]" || !strings.Contains(got.Blocked, want) || !strings.Contains(got.Blocked, "Times") {
			t.Errorf("%s: %+v", reason, got)
		}
	}
}
