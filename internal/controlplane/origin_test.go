package controlplane_test

import (
	"context"
	"errors"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
)

// copies são os caminhos que transformam o workspace de uma sandbox num
// blueprint que a dona pode passar adiante.
var copies = map[string]func(e cptest.Env, sandboxID string) (cp.Blueprint, error){
	"salvar": func(e cptest.Env, id string) (cp.Blueprint, error) {
		return e.Blueprints.Save(context.Background(), e.Bia, id, blueprints.SaveRequest{Name: "Salvo"})
	},
	"salvar e duplicar": func(e cptest.Env, id string) (cp.Blueprint, error) {
		b, err := e.Blueprints.Save(context.Background(), e.Bia, id, blueprints.SaveRequest{Name: "Salvo"})
		if err != nil {
			return b, err
		}
		return e.Blueprints.Duplicate(context.Background(), e.Bia, b.ID)
	},
	"proposta": func(e cptest.Env, id string) (cp.Blueprint, error) {
		ctx := context.Background()
		if _, err := e.Blueprints.Propose(ctx, id, blueprints.ProposeRequest{Name: "Proposto"}); err != nil {
			return cp.Blueprint{}, err
		}
		list, err := e.Blueprints.Proposals(ctx, e.Bia)
		if err != nil {
			return cp.Blueprint{}, err
		}
		return e.Blueprints.ApproveProposal(ctx, e.Bia, list[0].ID, "")
	},
	"agente e duplicar": func(e cptest.Env, id string) (cp.Blueprint, error) {
		b, err := e.Blueprints.AgentCreate(context.Background(), id, blueprints.SaveRequest{Name: "Do agente"})
		if err != nil {
			return b, err
		}
		return e.Blueprints.Duplicate(context.Background(), e.Bia, b.ID)
	},
}

// O workspace que veio do blueprint de um time não chega a toda a organização,
// seja o que for que aconteça com a sandbox, com o blueprint ou com o time.
func TestWorkspaceDoTimeNaoSaiDele(t *testing.T) {
	ctx := context.Background()
	move := func(t *testing.T, e *cptest.Env, id, to string) string {
		t.Helper()
		moved, err := e.Svc.MoveSandbox(ctx, e.Bia, id, to, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		return moved.ID
	}
	leave := func(t *testing.T, e *cptest.Env, u *cp.User) {
		t.Helper()
		if err := e.Store.RemoveMember(ctx, "web", u.ID); err != nil {
			t.Fatal(err)
		}
		*u, _ = e.Store.GetUser(ctx, u.ID)
	}
	for how, c := range map[string]struct {
		team   string // onde a cópia fica; vazio, só com a dona dela
		change func(t *testing.T, e *cptest.Env, sandboxID string) string
	}{
		"como nasceu": {"web", func(_ *testing.T, _ *cptest.Env, id string) string { return id }},
		"movida para um blueprint aberto": {"web", func(t *testing.T, e *cptest.Env, id string) string {
			withBigger(t, *e)
			return move(t, e, id, "maior")
		}},
		"movida duas vezes": {"web", func(t *testing.T, e *cptest.Env, id string) string {
			withBigger(t, *e)
			return move(t, e, move(t, e, id, "maior"), "linux-claude")
		}},
		"movida para o blueprint de outro time": {"", func(t *testing.T, e *cptest.Env, id string) string {
			withBigger(t, *e)
			other := cp.Blueprint{ID: "snap-dados", Name: "Dados", CreatedBy: e.Bia.ID, TeamID: "dados", OriginTeam: "dados", Private: true, SessionInit: "claude", Source: cp.BlueprintSnapshot}
			if err := e.Store.CreateBlueprint(ctx, other); err != nil {
				t.Fatal(err)
			}
			return move(t, e, move(t, e, id, "snap-dados"), "maior")
		}},
		"refeita ao retomar": {"web", func(t *testing.T, e *cptest.Env, id string) string {
			withBigger(t, *e)
			e.Prov.Fail["copy"] = errors.New("sem disco")
			id = move(t, e, id, "maior")
			delete(e.Prov.Fail, "copy")
			if _, err := e.Svc.Resume(ctx, e.Bia, id); err != nil {
				t.Fatal(err)
			}
			e.Svc.Wait()
			return id
		}},
		"entregue pela reserva": {"web", func(t *testing.T, e *cptest.Env, id string) string {
			sb, _ := e.Store.GetSandbox(ctx, id)
			if _, err := e.Svc.CreateSandbox(ctx, e.Bia, cp.CreateSandboxRequest{Blueprint: sb.Blueprint, RepoURL: sb.RepoURL, Pool: "trg-1"}); err != nil {
				t.Fatal(err)
			}
			e.Svc.Wait()
			claimed, err := e.Svc.ClaimWarm(ctx, e.Bia, "trg-1", sb.Blueprint, sb.ConnectionID, "", cp.VariableChoice{})
			if err != nil {
				t.Fatal(err)
			}
			return claimed.ID
		}},
		"a autora saiu do time": {"web", func(t *testing.T, e *cptest.Env, id string) string {
			leave(t, e, &e.Ana)
			return id
		}},
		"a dona da sandbox saiu do time": {"", func(t *testing.T, e *cptest.Env, id string) string {
			leave(t, e, &e.Bia)
			return id
		}},
		"o time acabou": {"", func(t *testing.T, e *cptest.Env, id string) string {
			if err := e.Store.DeleteTeam(ctx, "web"); err != nil {
				t.Fatal(err)
			}
			e.Bia, _ = e.Store.GetUser(ctx, e.Bia.ID)
			return id
		}},
	} {
		for what, copyIt := range copies {
			t.Run(how+", "+what, func(t *testing.T) {
				e, gil, _, sb := teamCopy(t)
				limits := e.Svc.DefaultLimits()
				limits.SandboxesPerUser = 5 // a troca que falhou deixa a anterior
				if err := e.Store.SetLimits(ctx, &limits); err != nil {
					t.Fatal(err)
				}
				b, err := copyIt(e, c.change(t, &e, sb.ID))
				if err != nil || b.TeamID != c.team || !b.Private {
					t.Fatalf("%+v %v", b, err)
				}
				if _, err := e.Blueprints.UserBlueprint(ctx, e.Bia, b.ID); err != nil {
					t.Errorf("a dona não usa a própria cópia: %v", err)
				}
				if _, err := e.Blueprints.UserBlueprint(ctx, gil, b.ID); err == nil {
					t.Error("quem é de fora usa a cópia")
				}
				// Uma sandbox feita da cópia carrega a mesma origem.
				next, err := e.Svc.CreateSandbox(ctx, e.Bia, cp.CreateSandboxRequest{Blueprint: b.ID, RepoURL: "https://gitlab.com/g/p.git"})
				if err != nil {
					t.Fatal(err)
				}
				e.Svc.Wait()
				if again, err := e.Blueprints.Save(ctx, e.Bia, next.ID, blueprints.SaveRequest{Name: "De novo"}); err != nil || again.TeamID != c.team || !again.Private {
					t.Errorf("cópia da cópia: %+v %v", again, err)
				}
			})
		}
	}
}

// O administrador que não é do time não alcança o blueprint dele.
func TestAdministradorDeForaNaoDuplicaBlueprintDoTime(t *testing.T) {
	e, _, bp, _ := teamCopy(t)
	if b, err := e.Blueprints.Duplicate(context.Background(), e.Admin, bp.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("%+v %v", b, err)
	}
}

// O que a pessoa põe num time também não volta a ser de todos depois que ela
// sai: o que os colegas acrescentaram está lá.
func TestBlueprintDoTimeFicaSoComADonaQueSaiu(t *testing.T) {
	ctx := context.Background()
	e, _, bp, _ := teamCopy(t)
	if err := e.Store.RemoveMember(ctx, "web", e.Ana.ID); err != nil {
		t.Fatal(err)
	}
	e.Ana, _ = e.Store.GetUser(ctx, e.Ana.ID)
	if b, err := e.Blueprints.Duplicate(ctx, e.Ana, bp.ID); err != nil || b.TeamID != "" || !b.Private {
		t.Errorf("%+v %v", b, err)
	}
}

// A base do repositório leva à sandbox seguinte o que a preparação do time fez;
// a origem vai junto.
func TestBaseDoRepositorioLevaAOrigem(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, &cptest.Live{}, nil)
	e.Prov.Instant = true
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	bp := cp.Blueprint{ID: "snap-web", Name: "Da web", CreatedBy: e.Ana.ID, TeamID: "web", OriginTeam: "web", Private: true, SessionInit: "claude", Setup: "make", Source: cp.BlueprintSnapshot}
	if err := e.Store.CreateBlueprint(ctx, bp); err != nil {
		t.Fatal(err)
	}
	repo := "https://gitlab.com/g/p.git"
	base := cp.RepoBase{Volume: "ra-base-1", OwnerID: e.Ana.ID, Repo: cp.RepoKey(repo), BlueprintID: bp.ID, CreatedAt: time.Now(), UsedAt: time.Now()}
	if err := e.Store.SaveRepoBase(ctx, base); err != nil {
		t.Fatal(err)
	}
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: bp.ID, RepoURL: repo})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if spec := e.Prov.Specs[len(e.Prov.Specs)-1]; spec.TemplateVolume != base.Volume {
		t.Fatalf("não partiu da base: %+v", spec)
	}
	if b, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, blueprints.SaveRequest{Name: "x"}); err != nil || b.TeamID != "web" {
		t.Errorf("%+v %v", b, err)
	}
}
