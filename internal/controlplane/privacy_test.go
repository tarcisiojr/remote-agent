package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
)

// O que o agente escreve é conteúdo da sessão: a atividade diz que aconteceu,
// e só a dona lê o texto. Uma ação que ninguém classificou não vaza.
func TestAtividadeSemOTextoDasSessoes(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMember})
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "web"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	secret := []string{cp.AuditAsk, cp.AuditProgress, cp.AuditSecretRequest, "task.instruction", "memory.create", "memory.update",
		"attachment.upload", "sandbox.rename", "acao.nova"}
	for _, action := range secret {
		e.Svc.Audit(ctx, e.Ana, action, sb.ID, "segredo")
	}
	for name, c := range map[string]struct {
		user  cp.User
		reads bool
	}{"dona": {e.Ana, true}, "membro": {e.Bia, false}} {
		work, err := e.Svc.Work(ctx, c.user, sb.ID)
		if err != nil || len(work.Activity) != len(secret)+1 {
			t.Fatalf("%s: %+v %v", name, work.Activity, err)
		}
		for _, a := range work.Activity {
			if a.Action == "sandbox.create" {
				if a.Detail == "" {
					t.Errorf("%s: o blueprint da sandbox não é conteúdo da sessão", name)
				}
			} else if (a.Detail == "segredo") != c.reads {
				t.Errorf("%s, %s: %q", name, a.Action, a.Detail)
			}
		}
	}
}

// Quem perdeu o acesso não empresta mais a conta de git aos agentes que deixou.
func TestContaDeGitDeQuemPerdeuOAcesso(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, cptest.Secrets{GitLab: &cptest.Credential{BaseURL: "https://gitlab.com", Token: "token-da-ana"}})
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://gitlab.com/g/p.git"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if g, err := e.Svc.AgentGit(ctx, sb.ID); err != nil || g.Token == "" {
		t.Fatalf("com acesso: %v", err)
	}
	for name, c := range map[string]struct {
		role     cp.Role
		disabled bool
	}{"auditora": {cp.RoleAuditor, false}, "bloqueada": {cp.RoleDev, true}} {
		if err := e.Store.SetUserAccess(ctx, e.Ana.ID, c.role, c.disabled); err != nil {
			t.Fatal(err)
		}
		if g, err := e.Svc.AgentGit(ctx, sb.ID); !errors.Is(err, cp.ErrForbidden) || g.Token != "" {
			t.Errorf("%s: token=%t %v", name, g.Token != "", err)
		}
		if _, _, err := e.Svc.AgentSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("ferramentas do agente da %s: %v", name, err)
		}
	}
}

// teamCopy é o cenário das cópias: um blueprint da Ana no time e uma sandbox da
// Bia, colega dela, feita com ele.
func teamCopy(t *testing.T) (cptest.Env, cp.User, cp.Blueprint, cp.Sandbox) {
	t.Helper()
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	gil := e.Person(t, "gil", cp.RoleDev)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMember})
	e.Team(t, "dados", map[*cp.User]cp.TeamRole{&e.Bia: cp.TeamMember})
	bp, err := e.Blueprints.Save(ctx, e.Ana, cptest.RunningSandbox(t, e).ID, blueprints.SaveRequest{Name: "Da web", TeamID: "web"})
	if err != nil {
		t.Fatal(err)
	}
	sb, err := e.Svc.CreateSandbox(ctx, e.Bia, cp.CreateSandboxRequest{Blueprint: bp.ID, RepoURL: "https://gitlab.com/g/p.git"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	return e, gil, bp, sb
}

func TestCopiaDoBlueprintDoTimeContinuaNele(t *testing.T) {
	ctx := context.Background()
	e, gil, _, sb := teamCopy(t)
	inTeam := func(how string, b cp.Blueprint, err error) {
		t.Helper()
		if err != nil || b.TeamID != "web" || !b.Private {
			t.Fatalf("%s: %+v %v", how, b, err)
		}
		if _, err := e.Blueprints.UserBlueprint(ctx, gil, b.ID); err == nil {
			t.Errorf("%s: quem é de fora vê", how)
		}
	}
	b, err := e.Blueprints.Save(ctx, e.Bia, sb.ID, blueprints.SaveRequest{Name: "Sem dizer o time"})
	inTeam("sem dizer o time", b, err)
	if _, err := e.Blueprints.Save(ctx, e.Bia, sb.ID, blueprints.SaveRequest{Name: "Outro time", TeamID: "dados"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("em outro time: %v", err)
	}

	if _, err := e.Blueprints.Propose(ctx, sb.ID, blueprints.ProposeRequest{Name: "Proposto"}); err != nil {
		t.Fatal(err)
	}
	list, _ := e.Blueprints.Proposals(ctx, e.Bia)
	b, err = e.Blueprints.ApproveProposal(ctx, e.Bia, list[0].ID, "")
	inTeam("proposta aprovada", b, err)

	// O que o agente prepara é só da dona da sandbox, mas compartilhá-lo não o
	// leva para fora do time de onde o workspace veio.
	b, err = e.Blueprints.AgentCreate(ctx, sb.ID, blueprints.SaveRequest{Name: "Do agente"})
	if err != nil || b.TeamID != "" || !b.Private {
		t.Fatalf("do agente: %+v %v", b, err)
	}
	if _, err := e.Blueprints.UserBlueprint(ctx, e.Ana, b.ID); err == nil {
		t.Error("o que o agente preparou é só da pessoa dele")
	}
	b, err = e.Blueprints.Duplicate(ctx, e.Bia, b.ID)
	inTeam("cópia do que o agente preparou", b, err)

	// Fora do time, a cópia que ficou com ela não vira de todos.
	if err := e.Store.RemoveMember(ctx, "web", e.Bia.ID); err != nil {
		t.Fatal(err)
	}
	e.Bia, _ = e.Store.GetUser(ctx, e.Bia.ID)
	if b, err := e.Blueprints.Duplicate(ctx, e.Bia, b.ID); err != nil || b.TeamID != "" || !b.Private {
		t.Errorf("depois de sair do time: %+v %v", b, err)
	}
	// Quem virou auditor ainda vê o que deixou, mas não faz cópias.
	if err := e.Store.SetUserAccess(ctx, e.Bia.ID, cp.RoleAuditor, false); err != nil {
		t.Fatal(err)
	}
	e.Bia, _ = e.Store.GetUser(ctx, e.Bia.ID)
	if _, err := e.Blueprints.Duplicate(ctx, e.Bia, b.ID); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("auditora: %v", err)
	}
}

// A proposta aprovada fica no time da sandbox em que o agente trabalhou.
func TestPropostaHerdaOTimeDaSandbox(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "web"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if _, err := e.Blueprints.Propose(ctx, sb.ID, blueprints.ProposeRequest{Name: "Proposto"}); err != nil {
		t.Fatal(err)
	}
	list, _ := e.Blueprints.Proposals(ctx, e.Ana)
	if b, err := e.Blueprints.ApproveProposal(ctx, e.Ana, list[0].ID, ""); err != nil || b.TeamID != "web" || !b.Private {
		t.Errorf("%+v %v", b, err)
	}
}

// leaving tira a pessoa do time, ou apaga o time, enquanto o volume é copiado.
type leaving struct {
	*cptest.Provider
	during func() error
	t      *testing.T
}

func (l leaving) SnapshotVolume(ctx context.Context, image, from, to string) error {
	if err := l.during(); err != nil {
		l.t.Error(err)
	}
	return l.Provider.SnapshotVolume(ctx, image, from, to)
}

func (l leaving) CopyVolume(ctx context.Context, image, from, to string) error {
	if err := l.during(); err != nil {
		l.t.Error(err)
	}
	return l.Provider.CopyVolume(ctx, image, from, to)
}

func TestSairDoTimeDuranteACopiaDoBlueprint(t *testing.T) {
	ctx := context.Background()
	for how, during := range map[string]func(cptest.Env, cp.User) error{
		"saiu":         func(e cptest.Env, u cp.User) error { return e.Store.RemoveMember(ctx, "web", u.ID) },
		"time apagado": func(e cptest.Env, _ cp.User) error { return e.Store.DeleteTeam(ctx, "web") },
	} {
		for what, copyIt := range map[string]func(cptest.Env, cp.Blueprint, cp.Sandbox) error{
			"salvar": func(e cptest.Env, _ cp.Blueprint, sb cp.Sandbox) error {
				_, err := e.Blueprints.Save(ctx, e.Bia, sb.ID, blueprints.SaveRequest{Name: "x"})
				return err
			},
			"duplicar": func(e cptest.Env, bp cp.Blueprint, _ cp.Sandbox) error {
				_, err := e.Blueprints.Duplicate(ctx, e.Bia, bp.ID)
				return err
			},
		} {
			e, _, bp, sb := teamCopy(t)
			before, _ := e.Store.ListBlueprints(ctx)
			e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, SandboxImage: "img:dev"}, e.Store, leaving{e.Prov, func() error { return during(e, e.Bia) }, t}, nil, nil)
			if err := copyIt(e, bp, sb); !errors.Is(err, cp.ErrInvalidInput) {
				t.Errorf("%s, %s: %v", how, what, err)
			}
			if after, _ := e.Store.ListBlueprints(ctx); len(after) != len(before) {
				t.Errorf("%s, %s: a cópia ficou: %+v", how, what, after)
			}
		}
	}
}

// O título de um vínculo é escrito pelo agente ou vem do evento.
func TestTituloDoVinculoSoParaADona(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMember})
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "web"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	err = errors.Join(
		e.Svc.AddLink(ctx, sb.ID, cp.Link{Kind: cp.LinkIssue, Source: "Jira", Ref: "PROJ-45", Title: "segredo do agente", URL: "https://jira.example.com/PROJ-45"}),
		e.Store.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", Provider: "gitlab", OwnerID: e.Ana.ID, TeamID: "web"}),
		e.Store.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: e.Ana.ID, SandboxID: sb.ID, Project: "g/p", IssueIID: 7, Title: "segredo do evento", Branch: "b", State: cp.TaskRunning}),
	)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		user  cp.User
		reads bool
	}{"dona": {e.Ana, true}, "membro": {e.Bia, false}} {
		work, err := e.Svc.Work(ctx, c.user, sb.ID)
		if err != nil || len(work.Links) != 2 || !slices.ContainsFunc(work.Links, func(l cp.Link) bool { return l.Ref == "PROJ-45" }) {
			t.Fatalf("%s: %+v %v", name, work.Links, err)
		}
		for _, l := range work.Links {
			if (l.Title != "") != c.reads || l.TitleHidden == c.reads {
				t.Errorf("%s: %+v", name, l)
			}
		}
	}
}
