package automation_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/toolhook"
)

// Gatilhos e agendamentos do time que agem com a conta de robô dele.

const (
	labRepo = "https://gitlab.com/acme/api"
	hubRepo = "https://github.com/acme/api"
)

// notices guarda os avisos que iriam às pessoas.
type notices struct {
	mu  sync.Mutex
	got []string
}

func (n *notices) Notify(_ context.Context, userID, text string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.got = append(n.got, userID+": "+text)
	return nil
}

func (n *notices) about(text string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(n.got), func(s string) bool { return !strings.Contains(s, text) }))
}

// vault é o cofre das sandboxes, com o token de toda conta.
type vault struct{ cptest.Secrets }

func (vault) ConnectionToken(ctx context.Context, c cp.Connection) (string, error) {
	return tokens{}.ConnectionToken(ctx, c)
}

// robotTeam tem a Ana e a Bia no time web, com o robô acme-bot no gitlab.com
// ("bot") e no github.com ("bot-hub"), liberado para acme. Ninguém tem conta pessoal.
func robotTeam(t *testing.T) (cptest.AutoEnv, *storetest.Faulty, *notices) {
	t.Helper()
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{})
	db := storetest.NewFaulty(a.Store)
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20, SCM: cptest.SCM(a.Commenter)}, db, a.Prov, cptest.LiveAll{Store: a.Store}, vault{})
	a.BuildAuto(db, cp.NewAccounts(db, tokens{}, cptest.SCM(a.Commenter)))
	told := &notices{}
	a.Svc.UseNotifier(told, "")
	ok(t, a.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{TeamAccounts: true, MaintainersEdit: true}}))
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember, &a.Bia: cp.TeamMaintainer})
	a.Team(t, "dados", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember})
	addAccount(t, a, cp.Connection{ID: "bot", TeamID: "web", BaseURL: "https://gitlab.com", Username: "acme-bot"})
	addAccount(t, a, cp.Connection{ID: "bot-hub", TeamID: "web", BaseURL: "https://github.com", Username: "acme-bot"})
	return a, db, told
}

func ok(t *testing.T, errs ...error) {
	t.Helper()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
}

func addAccount(t *testing.T, a cptest.AutoEnv, c cp.Connection) {
	t.Helper()
	c.Name, c.Provider, c.Repositories = c.ID, cp.ProviderGitLab, cp.AllRepos
	if strings.Contains(c.BaseURL, "github") {
		c.Provider = cp.ProviderGitHub
	}
	if c.TeamID != "" {
		c.Repositories = cp.RepoRule{Only: []string{strings.TrimPrefix(c.BaseURL, "https://") + "/acme"}}
	}
	ok(t, a.Store.CreateConnection(context.Background(), c, 0))
}

// personalOf dá à Ana uma conta pessoal.
func personalOf(t *testing.T, a cptest.AutoEnv, server, username string) {
	t.Helper()
	addAccount(t, a, cp.Connection{ID: "minha-" + username, OwnerID: a.Ana.ID, BaseURL: server, Username: username})
}

func robotTrigger(t *testing.T, a cptest.AutoEnv, repo string, allowed ...string) (cp.Trigger, string) {
	t.Helper()
	tr, secret, err := a.Auto.CreateTrigger(context.Background(), a.Ana, automation.CreateTriggerRequest{RepoURL: repo, Blueprint: "linux-claude", TeamID: "web", AllowedUsers: allowed})
	if err != nil || !strings.HasPrefix(tr.ConnectionID, "bot") {
		t.Fatalf("gatilho com o robô: %+v %v", tr, err)
	}
	return tr, secret
}

func issueHook(author string, iid int) []byte {
	return fmt.Appendf(nil, `{"object_kind":"issue","project":{"path_with_namespace":"acme/api"},"user":{"username":%q},"object_attributes":{"iid":%d,"title":"x","action":"open"},"labels":[{"title":"agent"}]}`, author, iid)
}

func noteHook(author, body string, iid int) []byte {
	return fmt.Appendf(nil, `{"object_kind":"note","project":{"path_with_namespace":"acme/api"},"user":{"username":%q},"object_attributes":{"note":%q,"noteable_type":"Issue","action":"create"},"issue":{"iid":%d,"title":"x"}}`, author, body, iid)
}

func TestQuemComandaOGatilhoComORobo(t *testing.T) {
	personal := func(server string, names ...string) func(*testing.T, cptest.AutoEnv) {
		return func(t *testing.T, a cptest.AutoEnv) {
			for _, n := range names {
				personalOf(t, a, server, n)
			}
		}
	}
	for name, c := range map[string]struct {
		before  func(*testing.T, cptest.AutoEnv)
		allowed []string
		// users comandam; vazio, o gatilho não é criado.
		users, others, ignored []string
	}{
		"uma conta pessoal":                 {before: personal("https://gitlab.com", "ana"), users: []string{"ana", "ANA"}, others: []string{"acme-bot", "caio", ""}},
		"duas contas pessoais":              {before: personal("https://gitlab.com", "ana", "ana-lima"), users: []string{"ana", "ana-lima"}, others: []string{"acme-bot", "caio"}},
		"nenhuma":                           {},
		"só em outro servidor":              {before: personal("https://github.com", "ana")},
		"nenhuma, com um liberado":          {allowed: []string{"caio"}, users: []string{"caio"}, others: []string{"ana", "acme-bot"}},
		"pessoal e liberado":                {before: personal("https://gitlab.com", "ana"), allowed: []string{"caio"}, users: []string{"ana", "caio"}, others: []string{"dora"}},
		"o robô liberado por engano":        {before: personal("https://gitlab.com", "ana"), allowed: []string{"Acme-Bot"}, users: []string{"ana"}, others: []string{"acme-bot"}, ignored: []string{"Acme-Bot"}},
		"só o robô liberado":                {allowed: []string{"acme-bot"}},
		"o robô conectado como pessoal":     {before: personal("https://gitlab.com", "acme-bot")},
		"o robô como pessoal e um liberado": {before: personal("https://gitlab.com", "acme-bot"), allowed: []string{"caio"}, users: []string{"caio"}, others: []string{"acme-bot"}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			a, _, _ := robotTeam(t)
			if c.before != nil {
				c.before(t, a)
			}
			if len(c.users) == 0 {
				_, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: labRepo, Blueprint: "linux-claude", TeamID: "web", AllowedUsers: c.allowed})
				if reasonOf(err) != cp.AccountUncommanded || !strings.Contains(err.Error(), "liberar o usuário de alguém") {
					t.Errorf("sem ninguém que comande: %v", err)
				}
				if all, _ := a.Store.ListTriggers(ctx, cp.Everything); len(all) != 0 {
					t.Errorf("criou: %+v", all)
				}
				return
			}
			tr, _ := robotTrigger(t, a, labRepo, c.allowed...)
			for i, author := range append(slices.Clone(c.users), c.others...) {
				_, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "acme/api", IID: i + 1, Title: "x", Author: author})
				commands := i < len(c.users)
				if commands != (err == nil) {
					t.Errorf("%q comanda: %t, veio %v", author, commands, err)
				}
				if author == "acme-bot" && !errors.Is(err, automation.ErrAgentNote) {
					t.Errorf("o robô: %v", err)
				}
			}
			a.Auto.Wait()
			states, err := a.Auto.States(ctx, tr)
			if err != nil || states[0].TeamAccount != "acme-bot" || states[0].Blocked != "" || !slices.Equal(states[0].Commanders.Ignored, c.ignored) {
				t.Errorf("na tela: %+v %v", states, err)
			}
		})
	}
}

// O que já existia com conta pessoal segue igual, mesmo com mais de uma conta
// do dono e com um robô liberado para o repositório.
func TestGatilhoComContaPessoalNaoMuda(t *testing.T) {
	ctx := context.Background()
	a, _, _ := robotTeam(t)
	personalOf(t, a, "https://gitlab.com", "ana")
	personalOf(t, a, "https://gitlab.com", "ana-lima")
	old := cp.Trigger{ID: "trg-antigo", Provider: cp.ProviderGitLab, OwnerID: a.Ana.ID, TeamID: "web", Blueprint: "linux-claude", RepoURL: labRepo, Label: "agent", AllowedUsers: []string{"caio"}}
	ok(t, a.Store.CreateTrigger(ctx, old))
	for i, c := range []struct {
		author   string
		commands bool
	}{{"ana", true}, {"caio", true}, {"ana-lima", false}, {"acme-bot", false}} {
		_, err := a.Auto.StartIssueTask(ctx, old, automation.IssueInput{Project: "acme/api", IID: i + 1, Title: "x", Author: c.author})
		if c.commands != (err == nil) || !c.commands && !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%s: %v", c.author, err)
		}
	}
	a.Auto.Wait()
	if tr, _ := a.Store.GetTrigger(ctx, old.ID); tr.ConnectionID != "minha-ana" {
		t.Errorf("a conta mudou: %q", tr.ConnectionID)
	}
	for _, text := range a.Commenter.Comments {
		if strings.Contains(text, "a pedido de") {
			t.Errorf("o rodapé da conta pessoal mudou: %q", text)
		}
	}
}

func TestORoboNaoAcionaASiMesmo(t *testing.T) {
	ctx := context.Background()
	a, _, _ := robotTeam(t)
	personalOf(t, a, "https://gitlab.com", "ana")
	// Dois gatilhos do mesmo robô: o que um escreve chega ao outro.
	one, secret1 := robotTrigger(t, a, labRepo)
	two, secret2 := robotTrigger(t, a, labRepo)
	ok(t, a.Store.SetTriggerListen(ctx, two.ID, cp.ListenAll, ""))
	if out, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, one.ID, gitlabHeader(secret1), issueHook("ana", 7)); err != nil || out.TaskID == "" {
		t.Fatalf("a pessoa: %+v %v", out, err)
	}
	a.Auto.Wait()
	before, _ := a.Store.GetTrigger(ctx, one.ID)
	closed := []byte(`{"object_kind":"merge_request","project":{"path_with_namespace":"acme/api"},"user":{"username":"acme-bot"},"object_attributes":{"iid":3,"action":"close","state":"closed","source_branch":"agent/issue-7","url":"https://gitlab.com/acme/api/-/merge_requests/3"}}`)
	for name, body := range map[string][]byte{"issue": issueHook("acme-bot", 8), "comentário": noteHook("acme-bot", "sem a marca da plataforma", 7), "o MR que ele fechou": closed} {
		for id, secret := range map[string]string{one.ID: secret1, two.ID: secret2} {
			if out, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, id, gitlabHeader(secret), body); err != nil || out.TaskID != "" {
				t.Errorf("%s: %+v %v", name, out, err)
			}
		}
	}
	a.Auto.Wait()
	if tasks, _ := a.Store.ListTasks(ctx, ""); len(tasks) != 1 || len(a.Sessions.Inputs) != 0 {
		t.Errorf("tarefas %+v, mensagens %q", tasks, a.Sessions.Inputs)
	}
	if after, _ := a.Store.GetTrigger(ctx, one.ID); after.LastEvent != before.LastEvent {
		t.Errorf("o último evento virou %q", after.LastEvent)
	}
	// O que ele escreveu na issue também não é uma instrução.
	task, _ := a.Store.FindTaskByIssue(ctx, one.ID, 7)
	if got, err := a.Auto.ReadIssue(ctx, task.SandboxID); err != nil || got.AuthorInstructs {
		t.Errorf("a issue lida: %+v %v", got, err)
	}
}

// losses são os jeitos de um gatilho perder a conta do time.
func losses(a cptest.AutoEnv) map[string]func() error {
	ctx := context.Background()
	return map[string]func() error{
		"saiu do time": func() error { return a.Store.RemoveMember(ctx, "web", a.Ana.ID) },
		"contas de time desligadas": func() error {
			return a.Store.SetOrganization(ctx, cp.Organization{Name: "Acme"})
		},
		"conta apagada": func() error { return a.Store.DeleteConnection(ctx, "bot") },
		"conta de outro servidor": func() error {
			old, err := a.Store.GetConnection(ctx, "bot")
			next := old
			next.BaseURL, next.Username = "https://git.example.com", "outro-bot"
			return errors.Join(err, a.Store.UpdateConnection(ctx, old, next))
		},
		"repositório fora da lista": func() error {
			old, err := a.Store.GetConnection(ctx, "bot")
			next := old
			next.Repositories = cp.RepoRule{Only: []string{"gitlab.com/outro"}}
			return errors.Join(err, a.Store.UpdateConnection(ctx, old, next))
		},
	}
}

// Sem a conta do time, tudo para com o motivo, e nada passa para a pessoal.
func TestSemAContaDoTimeTudoPara(t *testing.T) {
	probe, _, _ := robotTeam(t)
	for name := range losses(probe) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			a, _, told := robotTeam(t)
			personalOf(t, a, "https://gitlab.com", "ana")
			tr, secret := robotTrigger(t, a, labRepo)
			setWarm(t, a, tr.ID, 1)
			ok(t, a.Auto.KeepWarm(ctx))
			if pool := pooled(t, a, tr.ID); len(pool) != 1 || pool[0].ConnectionID != "bot" || pool[0].AccountTeam != "web" {
				t.Fatalf("reserva: %+v", pool)
			}
			running := issue(t, a, mustTrigger(t, a, tr.ID), "acme/api")
			tool, toolSecret, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{Source: toolhook.Grafana, Name: "Alertas", RepoURL: labRepo, Blueprint: "linux-claude", TeamID: "web"})
			ok(t, err)
			req := cptest.ScheduleRequest()
			req.RepoURL, req.TeamID = labRepo, "web"
			schedule, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
			ok(t, err)
			if tool.ConnectionID != "bot" || schedule.ConnectionID != "bot" || running.ConnectionID != "bot" || running.AccountTeam != "web" {
				t.Fatalf("contas: %q %q %+v", tool.ConnectionID, schedule.ConnectionID, running)
			}
			// O agendamento já tem a sandbox: ele também não pode seguir nela.
			ok(t, a.Auto.RunSchedule(ctx, a.Ana, schedule.ID))
			a.Auto.Wait()
			a.Svc.Wait()
			sessions, inputs := len(a.Sessions.Created), len(a.Sessions.Inputs)

			ok(t, losses(a)[name]())
			for range 2 { // o segundo aviso igual não sai
				out, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, gitlabHeader(secret), issueHook("ana", 9))
				if err != nil || out.TaskID != "" || !strings.HasPrefix(out.Result, "não tratado: ") {
					t.Errorf("gatilho: %+v %v", out, err)
				}
			}
			alert := []byte(`{"status":"firing","title":"Erro","groupKey":"g1","alerts":[{"status":"firing","labels":{"alertname":"Erro"}}]}`)
			if out, err := a.Auto.ReceiveTool(ctx, tool.ID, alert, toolSecret, ""); err != nil || out.TaskID != "" || !strings.HasPrefix(out.Result, "não tratado: ") {
				t.Errorf("ferramenta: %+v %v", out, err)
			}
			due := mustTrigger(t, a, schedule.ID)
			ok(t, a.Auto.RunDue(ctx, *due.NextRunAt))
			ok(t, a.Auto.KeepWarm(ctx))
			a.Auto.Wait()
			a.Svc.Wait()
			if got := mustTrigger(t, a, schedule.ID).LastEvent; !strings.HasPrefix(got, "não executou: ") {
				t.Errorf("agendamento: %q", got)
			}
			if pool := pooled(t, a, tr.ID); len(pool) != 0 {
				t.Errorf("a reserva ficou: %+v", pool)
			}
			if len(a.Sessions.Created) != sessions || len(a.Sessions.Inputs) != inputs {
				t.Errorf("o agente trabalhou: %q %q", a.Sessions.Created[sessions:], a.Sessions.Inputs[inputs:])
			}
			for _, id := range []string{tr.ID, tool.ID, schedule.ID} {
				now := mustTrigger(t, a, id)
				if now.ConnectionID != "bot" {
					t.Errorf("%s passou para %q", id, now.ConnectionID)
				}
				if states, err := a.Auto.States(ctx, now); err != nil || states[0].Blocked == "" {
					t.Errorf("%s sem o motivo na tela: %+v %v", id, states, err)
				}
			}
			if _, err := a.Svc.AgentGit(ctx, running.ID); !cp.AccountLost(err) {
				t.Errorf("a sandbox em uso ainda tem git: %v", err)
			}
			if got, _ := a.Store.GetSandbox(ctx, running.ID); got.ConnectionID != "bot" {
				t.Errorf("a sandbox passou para %q", got.ConnectionID)
			}
			a.Svc.Wait()
			if n, m := told.about("Gatilho parado"), told.about("Tarefa agendada parada"); n != 2 || m != 1 {
				t.Errorf("avisos: %d de gatilho e %d de agendamento em %q", n, m, told.got)
			}
		})
	}
}

func mustTrigger(t *testing.T, a cptest.AutoEnv, id string) cp.Trigger {
	t.Helper()
	tr, err := a.Store.GetTrigger(context.Background(), id)
	ok(t, err)
	return tr
}

// Sem a última conta pessoal, o gatilho para de aceitar comandos; liberar alguém o traz de volta.
func TestQuemComandavaSaiu(t *testing.T) {
	ctx := context.Background()
	a, db, told := robotTeam(t)
	personalOf(t, a, "https://gitlab.com", "ana")
	tr, secret := robotTrigger(t, a, labRepo)
	ok(t, a.Store.DeleteConnection(ctx, "minha-ana"))
	out, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, gitlabHeader(secret), issueHook("ana", 7))
	if err != nil || !strings.HasPrefix(out.Result, "não tratado: ninguém pode comandar o agente") {
		t.Errorf("%+v %v", out, err)
	}
	a.Svc.Wait()
	if told.about("Gatilho parado") != 1 {
		t.Errorf("avisos: %q", told.got)
	}
	if states, err := a.Auto.States(ctx, tr); err != nil || !strings.HasPrefix(states[0].Blocked, "ninguém pode comandar") {
		t.Errorf("na tela: %+v %v", states, err)
	}
	allow := func(users ...string) error {
		_, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{AllowedUsers: &users})
		return err
	}
	if err := allow("acme-bot"); reasonOf(err) != cp.AccountUncommanded {
		t.Errorf("só o robô: %v", err)
	}
	ok(t, allow("caio"))
	if out, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, gitlabHeader(secret), issueHook("caio", 7)); err != nil || out.TaskID == "" {
		t.Errorf("o liberado: %+v %v", out, err)
	}
	a.Auto.Wait()
	if err := allow(); reasonOf(err) != cp.AccountUncommanded || len(mustTrigger(t, a, tr.ID).AllowedUsers) != 1 {
		t.Errorf("tirar o último: %v", err)
	}
	for _, op := range []string{"GetConnection", "TeamConnections"} {
		db.Fail(op)
		if err := allow("dora"); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", op, err)
		}
	}
	db.Fail()
}

func TestTrocarAContaDoGatilhoPeloRobo(t *testing.T) {
	ctx := context.Background()
	a, _, _ := robotTeam(t)
	personalOf(t, a, "https://gitlab.com", "ana")
	req := automation.CreateTriggerRequest{RepoURL: labRepo, Blueprint: "linux-claude", TeamID: "web", ConnectionID: "minha-ana"}
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, req)
	if err != nil || tr.ConnectionID != "minha-ana" {
		t.Fatalf("a pessoal escolhida: %+v %v", tr, err)
	}
	setWarm(t, a, tr.ID, 1)
	ok(t, a.Auto.KeepWarm(ctx))
	first := pooled(t, a, tr.ID)[0]
	sb := issue(t, a, mustTrigger(t, a, tr.ID), "acme/api")
	ok(t, a.Auto.KeepWarm(ctx))
	spare := pooled(t, a, tr.ID)[0]
	if sb.ID != first.ID || sb.AccountTeam != "" {
		t.Fatalf("a tarefa: %+v", sb)
	}
	// Quem edita sem ser o dono não escolhe a conta.
	robot := automation.TriggerPatch{ConnectionID: new("bot")}
	if _, err := a.Auto.UpdateTrigger(ctx, a.Bia, tr.ID, robot); !errors.Is(err, cp.ErrNotFound) && !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("a maintainer: %v", err)
	}
	_, err = a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, robot)
	ok(t, err)
	if got, _ := a.Store.GetSandbox(ctx, sb.ID); got.ConnectionID != "bot" || got.AccountTeam != "web" || got.OriginTeam != "web" {
		t.Errorf("a sandbox da tarefa: %+v", got)
	}
	ok(t, a.Auto.KeepWarm(ctx))
	if pool := pooled(t, a, tr.ID); len(pool) != 1 || pool[0].ID == spare.ID || pool[0].ConnectionID != "bot" {
		t.Errorf("a reserva feita com a pessoal ficou: %+v", pool)
	}
	spare = pooled(t, a, tr.ID)[0]
	_, err = a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{ConnectionID: new("minha-ana")})
	ok(t, err, a.Auto.KeepWarm(ctx))
	if pool := pooled(t, a, tr.ID); len(pool) != 1 || pool[0].ID == spare.ID || pool[0].AccountTeam != "" {
		t.Errorf("a reserva lida pelo robô ficou: %+v", pool)
	}
	ok(t, a.Store.DeleteConnection(ctx, "minha-ana"))
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, robot); reasonOf(err) != cp.AccountUncommanded {
		t.Errorf("trocar sem ninguém que comande: %v", err)
	}
}

func TestAgendamentoComORobo(t *testing.T) {
	ctx := context.Background()
	a, db, _ := robotTeam(t)
	personalOf(t, a, "https://gitlab.com", "ana")
	addAccount(t, a, cp.Connection{ID: "bot-dados", TeamID: "dados", BaseURL: "https://gitlab.com", Username: "dados-bot"})
	req := cptest.ScheduleRequest()
	req.RepoURL, req.TeamID = labRepo, "web"
	for name, c := range map[string]struct {
		change func(*automation.ScheduleRequest)
		want   string // a conta, ou um trecho do erro
	}{
		"sem mudar nada":                  {func(*automation.ScheduleRequest) {}, "bot"},
		"outro time, sem dizer a conta":   {func(r *automation.ScheduleRequest) { r.TeamID = "dados" }, "não vai com ele para outro time"},
		"tirar do time":                   {func(r *automation.ScheduleRequest) { r.TeamID = "" }, "não vai com ele para outro time"},
		"tirar do time, com a pessoal":    {func(r *automation.ScheduleRequest) { r.TeamID, r.ConnectionID = "", "minha-ana" }, "minha-ana"},
		"outro time, com o robô dele":     {func(r *automation.ScheduleRequest) { r.TeamID, r.ConnectionID = "dados", "bot-dados" }, "bot-dados"},
		"outro time, com o robô de antes": {func(r *automation.ScheduleRequest) { r.TeamID, r.ConnectionID = "dados", "bot" }, "não vai com ele para outro time"},
		"repositório que ele alcança":     {func(r *automation.ScheduleRequest) { r.RepoURL = "https://gitlab.com/acme/site" }, "bot"},
		"repositório fora da lista":       {func(r *automation.ScheduleRequest) { r.RepoURL = "https://gitlab.com/outro/x" }, "não está liberada para gitlab.com/outro/x"},
		"repositório de outro servidor":   {func(r *automation.ScheduleRequest) { r.RepoURL = hubRepo }, "escolha outra conta"},
		"sem repositório":                 {func(r *automation.ScheduleRequest) { r.RepoURL = "" }, ""},
		"outro repositório, com a da pessoa": {func(r *automation.ScheduleRequest) {
			r.RepoURL, r.ConnectionID = "https://gitlab.com/outro/x", "minha-ana"
		}, "minha-ana"},
		"pausar com o robô segue com o robô": {func(r *automation.ScheduleRequest) { r.Paused = true }, "bot"},
	} {
		s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
		if err != nil || s.ConnectionID != "bot" {
			t.Fatalf("novo: %+v %v", s, err)
		}
		next := req
		c.change(&next)
		got, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, next)
		if err == nil && got.ConnectionID != c.want || err != nil && (c.want == "" || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %q %v", name, got.ConnectionID, err)
		}
		ok(t, a.Store.DeleteTrigger(ctx, s.ID))
	}
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	ok(t, err)
	next := req
	next.RepoURL = "https://gitlab.com/acme/site"
	db.Fail("GetConnection")
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, next); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("banco fora do ar: %v", err)
	}
}

// No servidor, tudo aparece como o robô: o texto diz a pedido de quem foi e quem
// autorizou, mesmo com a autoria desligada.
func TestAPedidoDeQuemComORobo(t *testing.T) {
	for provider, repo := range map[string]string{cp.ProviderGitLab: labRepo, cp.ProviderGitHub: hubRepo} {
		t.Run(provider, func(t *testing.T) {
			ctx := context.Background()
			a, db, _ := robotTeam(t)
			ok(t, a.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{
				TeamAccounts: true, Authorship: cp.Authorship{Comment: new(false), Commit: new(false), MergeRequest: new(false)},
			}}))
			tr, _ := robotTrigger(t, a, repo, "bia", "caio")
			if tr.Provider != provider {
				t.Fatalf("servidor: %q", tr.Provider)
			}
			if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "acme/api", IID: 7, Title: "x", Author: "bia"}); err != nil {
				t.Fatal(err)
			}
			a.Auto.Wait()
			if got := strings.Join(a.Sessions.Trailers[0], "|"); !strings.HasSuffix(got, "|Authorized-By: Ana|Requested-By: bia") {
				t.Errorf("commit: %s", got)
			}
			task, err := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
			ok(t, err)
			said := func() string {
				t.Helper()
				_, err := a.Auto.CommentIssue(ctx, task.SandboxID, task.Session, "Feito.")
				ok(t, err)
				return a.Commenter.Comments[len(a.Commenter.Comments)-1]
			}
			const footer = "Agente: Claude Code (autônomo), acionado por uma issue, a pedido de %s, autorizado por Ana."
			if got := said(); !strings.Contains(got, fmt.Sprintf(footer, "bia")) {
				t.Errorf("comentário: %q", got)
			}
			// Quem comenta depois passa a ser quem pediu.
			ok(t, a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "acme/api", IssueIID: 7, Author: "caio", Body: "agora o site"}))
			a.Auto.Wait()
			if got := said(); !strings.Contains(got, fmt.Sprintf(footer, "caio")) {
				t.Errorf("depois de outra pessoa: %q", got)
			}
			sb, err := a.Store.GetSandbox(ctx, task.SandboxID)
			ok(t, err)
			_, _, err = a.Svc.OpenAgentMergeRequest(ctx, a.Ana, sb, cp.AgentMergeRequest{Session: task.Session, MergeRequest: mr()})
			ok(t, err)
			if got := a.Commenter.Comments[len(a.Commenter.Comments)-1]; !strings.Contains(got, "!MR ") || !strings.Contains(got, fmt.Sprintf(footer, "caio")) {
				t.Errorf("MR: %q", got)
			}
			log, _ := a.Store.TargetAudit(ctx, []string{task.ID}, 20)
			if !slices.ContainsFunc(log, func(e cp.AuditEntry) bool {
				return e.Action == "task.comment" && strings.Contains(e.Detail, "do time web")
			}) {
				t.Errorf("a auditoria não diz a conta: %+v", log)
			}
			// Sem conseguir ler quem pediu, sai com quem autorizou.
			db.Fail("TaskRequester")
			if got := said(); !strings.Contains(got, "acionado por uma issue, autorizado por Ana.") {
				t.Errorf("sem o nome: %q", got)
			}
			db.Fail()
		})
	}
}

// Um agendamento ninguém pediu na hora: só o dono aparece.
func TestAgendamentoComORoboDizSoODono(t *testing.T) {
	ctx := context.Background()
	a, _, _ := robotTeam(t)
	req := cptest.ScheduleRequest()
	req.RepoURL, req.TeamID = labRepo, "web"
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req) // sem conta pessoal: ninguém precisa comandá-lo
	ok(t, err)
	ok(t, a.Auto.RunSchedule(ctx, a.Ana, s.ID))
	a.Auto.Wait()
	if got := strings.Join(a.Sessions.Trailers[0], "|"); !strings.HasSuffix(got, "|Authorized-By: Ana") {
		t.Errorf("commit: %s", got)
	}
	tasks, _ := a.Store.ListTasks(ctx, "")
	sb, err := a.Store.GetSandbox(ctx, tasks[0].SandboxID)
	ok(t, err)
	_, _, err = a.Svc.OpenAgentMergeRequest(ctx, a.Ana, sb, cp.AgentMergeRequest{Session: tasks[0].Session, MergeRequest: mr()})
	ok(t, err)
	if got := a.Commenter.Comments[0]; !strings.Contains(got, "acionado por um agendamento, autorizado por Ana.") {
		t.Errorf("MR: %q", got)
	}
}

// O token do robô é de quem cuida do time: a mensagem não manda a pessoa trocá-lo.
func TestTokenDoRoboSemPermissao(t *testing.T) {
	ctx := context.Background()
	a, _, _ := robotTeam(t)
	tr, _ := robotTrigger(t, a, labRepo, "bia")
	a.Auto.PublicURL = "https://agents.example.com"
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "acme/api", IID: 7, Title: "x", Author: "bia"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	a.Commenter.Err = scm.ErrUnauthorized
	_, errComment := a.Auto.CommentIssue(ctx, task.SandboxID, task.Session, "x")
	_, errRead := a.Auto.ReadIssue(ctx, task.SandboxID)
	for _, err := range []error{errComment, errRead} {
		if err == nil || !strings.Contains(err.Error(), "peça a quem cuida do time") {
			t.Errorf("%v", err)
		}
	}
	ok(t, a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "acme/api", IssueIID: 7, Author: "bia", Body: "e aí?"}))
	a.Auto.Wait()
	if got := mustTrigger(t, a, tr.ID).LastEvent; !strings.Contains(got, "o token da conta do time não deixa") {
		t.Errorf("no gatilho: %q", got)
	}
}

// mr é um MR que o agente abre.
func mr() scm.MergeRequest {
	return scm.MergeRequest{SourceBranch: "agent/x", TargetBranch: "main", Title: "Ajuste", Description: "Feito."}
}

// A conta que se perde enquanto a tarefa espera vaga também a para.
func TestTarefaEmEsperaPerdeAContaDoTime(t *testing.T) {
	probe, _, _ := robotTeam(t)
	for name := range losses(probe) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			a, _, _ := robotTeam(t)
			personalOf(t, a, "https://gitlab.com", "ana")
			oneRunning(t, a)
			tr, _ := robotTrigger(t, a, labRepo)
			busy := cptest.RunningSandbox(t, a.Env)
			if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "acme/api", IID: 7, Title: "x", Author: "ana"}); err != nil {
				t.Fatal(err)
			}
			if got := settled(t, a, tr, 7); got.State != cp.TaskWaiting {
				t.Fatalf("deveria esperar: %+v", got)
			}
			ok(t, losses(a)[name]())
			suspend(t, a, busy.ID)
			next(t, a)
			got := settled(t, a, tr, 7)
			if got.State != cp.TaskFailed || got.SandboxID != "" || len(a.Sessions.Created) != 0 {
				t.Errorf("a tarefa: %+v, sessões %q", got, a.Sessions.Created)
			}
		})
		t.Run(name+", com a sandbox já criada", func(t *testing.T) {
			ctx := context.Background()
			a, _, _ := robotTeam(t)
			personalOf(t, a, "https://gitlab.com", "ana")
			oneRunning(t, a)
			tr, _ := robotTrigger(t, a, labRepo)
			if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "acme/api", IID: 7, Title: "x", Author: "ana"}); err != nil {
				t.Fatal(err)
			}
			task := settled(t, a, tr, 7)
			suspend(t, a, task.SandboxID)
			busy := cptest.RunningSandbox(t, a.Env)
			a.Sessions.InputErr = errors.New("sandbox não conectada")
			ok(t, a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "acme/api", IssueIID: 7, Author: "ana", Body: "agora o site"}))
			if got := settled(t, a, tr, 7); got.State != cp.TaskWaiting {
				t.Fatalf("deveria esperar: %+v", got)
			}
			a.Sessions.InputErr = nil
			sessions, inputs := len(a.Sessions.Created), len(a.Sessions.Inputs)
			ok(t, losses(a)[name]())
			suspend(t, a, busy.ID)
			next(t, a)
			if got := settled(t, a, tr, 7); got.State != cp.TaskFailed || len(a.Sessions.Created) != sessions || len(a.Sessions.Inputs) != inputs {
				t.Errorf("o agente trabalhou: %+v, %q %q", got, a.Sessions.Created[sessions:], a.Sessions.Inputs[inputs:])
			}
		})
	}
}

// Um token de API não alcança as contas do time: nem escolhida, nem sozinha.
func TestTokenDeAPINaoUsaAContaDoTime(t *testing.T) {
	ctx := context.Background()
	a, _, _ := robotTeam(t)
	personalOf(t, a, "https://gitlab.com", "ana")
	script := a.Ana
	script.Token = &cp.TokenUse{ID: "tok", Scopes: cp.Scopes}
	req := automation.CreateTriggerRequest{RepoURL: labRepo, Blueprint: "linux-claude", TeamID: "web"}
	schedule := cptest.ScheduleRequest()
	schedule.RepoURL, schedule.TeamID = labRepo, "web"
	if tr, _, err := a.Auto.CreateTrigger(ctx, script, req); err != nil || tr.ConnectionID != "minha-ana" {
		t.Errorf("gatilho: %q %v", tr.ConnectionID, err)
	}
	if s, err := a.Auto.CreateSchedule(ctx, script, schedule); err != nil || s.ConnectionID != "minha-ana" {
		t.Errorf("agendamento: %q %v", s.ConnectionID, err)
	}
	req.ConnectionID, schedule.ConnectionID = "bot", "bot"
	if _, _, err := a.Auto.CreateTrigger(ctx, script, req); reasonOf(err) != cp.AccountGone {
		t.Errorf("gatilho com o robô: %v", err)
	}
	if _, err := a.Auto.CreateSchedule(ctx, script, schedule); reasonOf(err) != cp.AccountGone {
		t.Errorf("agendamento com o robô: %v", err)
	}
}

// Sem conseguir gravar quem pediu, o pedido é recusado: o servidor de código o
// envia de novo, e nada sai em nome de outra pessoa.
func TestFalhaDoBancoComORobo(t *testing.T) {
	ctx := context.Background()
	a, db, _ := robotTeam(t)
	personalOf(t, a, "https://gitlab.com", "ana")
	tr, _ := robotTrigger(t, a, labRepo)
	in := automation.IssueInput{Project: "acme/api", IID: 7, Title: "x", Author: "ana"}
	issue(t, a, tr, "acme/api")
	task := settled(t, a, tr, 7)
	inputs := len(a.Sessions.Inputs)
	note := automation.NoteInput{Project: "acme/api", IssueIID: 7, Author: "ana", Body: "e aí?"}
	closed := automation.CloseInput{Project: "acme/api", MRIID: 3, Branch: task.Branch, Author: "ana"}
	db.Fail("SetTaskRequester")
	if err := a.Auto.HandleNote(ctx, tr, note); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("comentário: %v", err)
	}
	if err := a.Auto.HandleClose(ctx, tr, closed); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("MR fechado: %v", err)
	}
	ok(t, a.Store.DeleteSandbox(ctx, task.SandboxID))
	if _, err := a.Auto.StartIssueTask(ctx, tr, in); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("de novo: %v", err)
	}
	if got := settled(t, a, tr, 7); got.State == cp.TaskStarting {
		t.Errorf("a tarefa ficou presa: %+v", got)
	}
	a.Auto.Wait()
	if len(a.Sessions.Inputs) != inputs {
		t.Errorf("chegou ao agente: %q", a.Sessions.Inputs[inputs:])
	}
	for _, op := range []string{"TeamConnections", "ListConnections"} {
		db.Fail(op)
		if _, err := a.Auto.States(ctx, tr); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("situação, %s: %v", op, err)
		}
		if _, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: labRepo, Blueprint: "linux-claude", TeamID: "web"}); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("novo, %s: %v", op, err)
		}
	}
}

// Sem saber de quem era a conta apagada, mudar o agendamento pede outra.
func TestAgendamentoComAContaApagadaPedeOutra(t *testing.T) {
	ctx := context.Background()
	a, _, _ := robotTeam(t)
	personalOf(t, a, "https://gitlab.com", "ana")
	req := cptest.ScheduleRequest()
	req.RepoURL, req.TeamID = labRepo, "web"
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	ok(t, err, a.Store.DeleteConnection(ctx, "bot"))
	req.RepoURL = "https://gitlab.com/acme/site"
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); reasonOf(err) != cp.AccountGone {
		t.Errorf("sem escolher: %v", err)
	}
	req.ConnectionID = "minha-ana"
	if got, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil || got.ConnectionID != "minha-ana" {
		t.Errorf("escolhendo: %+v %v", got, err)
	}
}

// Executar por um token um agendamento que já usa o robô não escolhe conta
// nenhuma: a tarefa segue com a dele.
func TestTokenExecutaOAgendamentoComORobo(t *testing.T) {
	ctx := context.Background()
	a, _, _ := robotTeam(t)
	req := cptest.ScheduleRequest()
	req.RepoURL, req.TeamID = labRepo, "web"
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	ok(t, err)
	script := a.Ana
	script.Token = &cp.TokenUse{ID: "tok", Scopes: cp.Scopes}
	ok(t, a.Auto.RunSchedule(ctx, script, s.ID))
	a.Auto.Wait()
	a.Svc.Wait()
	all, err := a.Store.ListSandboxes(ctx, cp.Everything)
	if err != nil || len(all) != 1 || all[0].ConnectionID != "bot" {
		t.Errorf("%+v %v", all, err)
	}
}

// Quem volta ao time religa o agendamento com o mesmo robô, se o escolher.
func TestVoltarAoTimeReligaOAgendamento(t *testing.T) {
	ctx := context.Background()
	a, _, _ := robotTeam(t)
	req := cptest.ScheduleRequest()
	req.RepoURL, req.TeamID = labRepo, "web"
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	ok(t, err, a.Store.RemoveMember(ctx, "web", a.Ana.ID))
	if got := mustTrigger(t, a, s.ID); got.TeamID != "" {
		t.Fatalf("fora do time: %+v", got)
	}
	ok(t, a.Store.AddMember(ctx, "web", a.Ana.ID, cp.TeamMember))
	a.Ana, err = a.Store.GetUser(ctx, a.Ana.ID)
	ok(t, err)
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sem escolher a conta: %v", err)
	}
	req.ConnectionID = "bot"
	got, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req)
	if err != nil || got.TeamID != "web" || got.ConnectionID != "bot" {
		t.Errorf("com a de antes: %+v %v", got, err)
	}
	ok(t, a.Auto.RunSchedule(ctx, a.Ana, s.ID))
	a.Auto.Wait()
	a.Svc.Wait()
}

// O motivo é do dono, e não da conta.
func TestDonoQueNaoUsaMaisAgentesTemMotivoProprio(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		role     cp.Role
		disabled bool
		want     string
	}{
		"bloqueado": {cp.RoleDev, true, "o acesso de quem é dono está bloqueado"},
		"auditor":   {cp.RoleAuditor, false, "o papel de quem é dono não deixa mais usar agentes"},
	} {
		a, _, told := robotTeam(t)
		personalOf(t, a, "https://gitlab.com", "ana")
		tr, secret := robotTrigger(t, a, labRepo)
		ok(t, a.Store.SetUserAccess(ctx, a.Ana.ID, c.role, c.disabled))
		out, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, gitlabHeader(secret), issueHook("ana", 9))
		a.Svc.Wait()
		if err != nil || !strings.Contains(out.Result, c.want) || told.about(c.want) != 1 {
			t.Errorf("%s: %+v %v %v", name, out, err, told.got)
		}
		states, err := a.Auto.States(ctx, mustTrigger(t, a, tr.ID))
		if err != nil || !strings.Contains(states[0].Blocked, c.want) {
			t.Errorf("%s, na lista: %+v %v", name, states, err)
		}
	}
}

// Um gatilho que ninguém comanda não abre tarefa: a reserva só gastaria a vaga.
func TestSemQuemComandeNaoHaReserva(t *testing.T) {
	ctx := context.Background()
	a, _, _ := robotTeam(t)
	personalOf(t, a, "https://gitlab.com", "ana")
	tr, _ := robotTrigger(t, a, labRepo)
	setWarm(t, a, tr.ID, 1)
	ok(t, a.Auto.KeepWarm(ctx))
	if pool := pooled(t, a, tr.ID); len(pool) != 1 {
		t.Fatalf("reserva: %+v", pool)
	}
	ok(t, a.Store.DeleteConnection(ctx, "minha-ana"), a.Auto.KeepWarm(ctx))
	a.Svc.Wait()
	if pool := pooled(t, a, tr.ID); len(pool) != 0 {
		t.Errorf("a reserva ficou: %+v", pool)
	}
	personalOf(t, a, "https://gitlab.com", "ana")
	ok(t, a.Auto.KeepWarm(ctx))
	if pool := pooled(t, a, tr.ID); len(pool) != 1 {
		t.Errorf("a reserva não voltou: %+v", pool)
	}
}

// swapAccounts troca a conta do gatilho pela do time depois que ele foi lido, e
// antes de o comentário sair.
type swapAccounts struct {
	cp.GitAccounts
	swapped bool
}

func (s *swapAccounts) TriggerAccount(ctx context.Context, t cp.Trigger) (cp.GitAccount, error) {
	if s.swapped {
		t.ConnectionID = "bot"
	}
	return s.GitAccounts.TriggerAccount(ctx, t)
}

// Vale a conta que publica, e não a que o gatilho tinha quando foi lido.
func TestComentarioDaContaTrocadaDizAPedidoDeQuem(t *testing.T) {
	ctx := context.Background()
	a, db, _ := robotTeam(t)
	personalOf(t, a, "https://gitlab.com", "ana")
	accounts := &swapAccounts{GitAccounts: cp.NewAccounts(db, tokens{}, cptest.SCM(a.Commenter))}
	a.BuildAuto(db, accounts)
	a.Auto.PublicURL = "https://agents.example.com"
	org, err := a.Store.Organization(ctx)
	ok(t, err)
	org.Policy.Authorship.Comment = new(false)
	ok(t, a.Store.SetOrganization(ctx, org))
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: labRepo, Blueprint: "linux-claude", TeamID: "web", ConnectionID: "minha-ana"})
	ok(t, err)
	sb := issue(t, a, tr, "acme/api")
	task := settled(t, a, tr, 7)
	accounts.swapped = true
	if _, err := a.Auto.CommentIssue(ctx, sb.ID, task.Session, "pronto"); err != nil {
		t.Fatal(err)
	}
	all := a.Commenter.Comments
	if got := all[len(all)-1]; !strings.Contains(got, "a pedido de ana") {
		t.Errorf("o robô comentou sem dizer a pedido de quem: %q", got)
	}
	a.Commenter.Err = scm.ErrUnauthorized
	_, err = a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "acme/api", IID: 8, Author: "ana", Title: "y"})
	ok(t, err)
	settled(t, a, tr, 8)
	if got := mustTrigger(t, a, tr.ID).LastEvent; !strings.Contains(got, "o token da conta do time não deixa o agente comentar") {
		t.Errorf("quem resolve o token recusado: %q", got)
	}
}
