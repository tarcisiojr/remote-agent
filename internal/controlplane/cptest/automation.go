package cptest

import (
	"context"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/github"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/profiles"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
)

// SCM são os servidores de código dos testes, todos com o cliente c.
func SCM(c scm.Client) scm.Registry {
	gl, gh := gitlab.Provider(gitlab.PublicURL, nil), github.Provider(github.PublicURL, nil)
	gl.Client, gh.Client = c, c
	gl.Images, _ = c.(scm.ImageClient)
	return scm.Registry{gl, gh}
}

// AutoEnv é o ambiente com a automação ligada.
type AutoEnv struct {
	Env
	Auto      *automation.Service
	Sessions  *Sessions
	Commenter *Commenter
	Typist    cp.Typist // nil, o agente não diz quando espera uma instrução
}

// SetupAuto monta o ambiente com toda sandbox rodando conectada ao Relay.
func SetupAuto(t *testing.T, accounts Accounts) AutoEnv {
	t.Helper()
	a := AutoEnv{Env: Setup(t, nil, nil), Sessions: &Sessions{}, Commenter: &Commenter{}}
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: Key}, MaxPerUser: 5}, a.Store, a.Prov, LiveAll{Store: a.Store}, nil)
	a.BuildAuto(a.Store, accounts)
	return a
}

// BuildAuto troca a automação por outra com estas dependências e sem esperas.
func (a *AutoEnv) BuildAuto(db cp.Store, accounts cp.GitAccounts) {
	a.Auto = automation.New(automation.Deps{
		Keys: agenttoken.Keys{Current: Key}, Sandboxes: a.Svc, Blueprints: a.Blueprints.Library, Store: db, Sessions: a.Sessions, Typist: a.Typist,
		Accounts: accounts, SCM: SCM(a.Commenter), Log: QuietLog(),
		Playbooks: profiles.New(db, a.Svc, a.Blueprints.Library, nil, QuietLog()),
	})
	a.Auto.PollInterval, a.Auto.ReadyTimeout, a.Auto.SettleTime = 5*time.Millisecond, 2*time.Second, 0
}

// SetupFaulty devolve um ambiente cujo banco falha sob demanda.
func SetupFaulty(t *testing.T, secrets cp.UserSecrets) (AutoEnv, *storetest.Faulty) {
	t.Helper()
	a := SetupAuto(t, Accounts{Username: "ana"})
	db := storetest.NewFaulty(a.Store)
	// MaxPerUser zerado usa o padrão.
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: Key}}, db, a.Prov, LiveAll{Store: a.Store}, secrets)
	a.Connect(t, secrets)
	a.BuildAuto(db, Accounts{Username: "ana"})
	a.Auto.PollInterval = time.Millisecond
	return a, db
}

// NewTrigger cria um gatilho da Ana para o repositório grupo/api.
func NewTrigger(t *testing.T, a AutoEnv) (cp.Trigger, string) {
	t.Helper()
	tr, secret, err := a.Auto.CreateTrigger(context.Background(), a.Ana, automation.CreateTriggerRequest{
		RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	return tr, secret
}

// StartedTask abre a tarefa da issue 7 e espera o agente começar.
func StartedTask(t *testing.T, a AutoEnv) cp.Trigger {
	t.Helper()
	tr, _ := NewTrigger(t, a)
	_, _ = a.Auto.StartIssueTask(context.Background(), tr, automation.IssueInput{Project: "grupo/api", IID: 7, Title: "x", Author: "ana"})
	a.Auto.Wait()
	a.Svc.Wait()
	return tr
}

// ScheduleRequest é uma tarefa agendada válida.
func ScheduleRequest() automation.ScheduleRequest {
	return automation.ScheduleRequest{
		Name: "Dependências", RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude",
		Instructions: "atualize as dependências", Cron: "0 9 * * 1-5", TimeZone: "America/Sao_Paulo",
	}
}

// NewSchedule cria uma tarefa agendada da Ana.
func NewSchedule(t *testing.T, a AutoEnv) cp.Trigger {
	t.Helper()
	s, err := a.Auto.CreateSchedule(context.Background(), a.Ana, ScheduleRequest())
	if err != nil {
		t.Fatal(err)
	}
	return s
}
