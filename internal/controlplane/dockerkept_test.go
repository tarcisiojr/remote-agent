package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

const dockerRefused = "o blueprint ganhou Docker depois que ela foi criada, e a organização não deixa usá-lo."

// setDocker cria o blueprint stack, ou o edita, com ou sem Docker.
func setDocker(t *testing.T, e cptest.Env, on bool) {
	t.Helper()
	ctx := context.Background()
	if err := e.Store.DeleteBlueprint(ctx, "stack"); err != nil && !errors.Is(err, cp.ErrNotFound) {
		t.Fatal(err)
	}
	if err := e.Store.CreateBlueprint(ctx, cp.Blueprint{ID: "stack", Name: "Stack", SessionInit: "claude", Docker: on, Source: cp.BlueprintSnapshot}); err != nil {
		t.Fatal(err)
	}
}

func onStack(t *testing.T, e cptest.Env, docker bool) cp.Sandbox {
	t.Helper()
	setDocker(t, e, docker)
	sb, err := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "stack"})
	if err != nil {
		t.Fatal(err)
	}
	return cptest.WaitState(t, e, sb.ID, cp.StateRunning)
}

// beforeDocker deixa a sandbox como as de antes de o Docker dela ser guardado.
func beforeDocker(t *testing.T, e cptest.Env, sb cp.Sandbox) cp.Sandbox {
	t.Helper()
	ctx := context.Background()
	sb.Docker = nil
	if err := errors.Join(e.Store.DeleteSandbox(ctx, sb.ID), e.Store.CreateSandbox(ctx, sb, cp.Quota{})); err != nil {
		t.Fatal(err)
	}
	return sb
}

// Refazer o ambiente usa o blueprint de agora, que pode ter ganhado Docker.
func TestRefazerNaoAcrescentaDockerContraARegra(t *testing.T) {
	for name, c := range map[string]struct {
		born, legacy, allowed, refused bool
	}{
		"nasceu sem":                  {refused: true},
		"nasceu sem, e a regra deixa": {allowed: true},
		"nasceu com":                  {born: true},
		"de antes de se guardar":      {legacy: true},
	} {
		check := func(t *testing.T, e cptest.Env, id string) {
			t.Helper()
			sb, err := e.Store.GetSandbox(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			if c.refused {
				if sb.State != cp.StateFailed || !strings.Contains(sb.LastError, dockerRefused) || sb.Docker == nil || *sb.Docker {
					t.Errorf("devia recusar: %+v", sb)
				}
				if strings.Contains(sb.LastError, "retome-a para recriar") || strings.Contains(sb.LastError, "escolha um blueprint") || !strings.Contains(sb.LastError, "Tire o Docker do blueprint ou peça") {
					t.Errorf("o motivo não diz o que resolve: %s", sb.LastError)
				}
				return
			}
			spec := e.Prov.Specs[len(e.Prov.Specs)-1]
			if sb.State != cp.StateRunning || spec.SandboxID != id || !spec.Docker || sb.Docker == nil || !*sb.Docker {
				t.Errorf("devia refazer com Docker: %+v %+v", sb, spec)
			}
		}
		t.Run(name+"/container perdido", func(t *testing.T) {
			l := setupLost(t)
			l.sb = onStack(t, l.Env, c.born)
			if c.legacy {
				l.sb = beforeDocker(t, l.Env, l.sb)
			}
			setDocker(t, l.Env, true)
			allowDocker(t, l.Env, c.allowed)
			l.lose(t)
			if _, err := l.Svc.Resume(context.Background(), l.Ana, l.sb.ID); err != nil {
				t.Fatal(err)
			}
			l.Svc.Wait()
			if l.recreated() == c.refused {
				t.Errorf("chamadas: %v", l.Prov.Calls)
			}
			check(t, l.Env, l.sb.ID)
		})
		t.Run(name+"/credencial cortada", func(t *testing.T) {
			a := setupAccess(t)
			a.sb = onStack(t, a.Env, c.born)
			if c.legacy {
				a.sb = beforeDocker(t, a.Env, a.sb)
			}
			setDocker(t, a.Env, true)
			allowDocker(t, a.Env, c.allowed)
			a.suspend(t)
			a.revoke(t)
			if _, err := a.Svc.Resume(context.Background(), a.Ana, a.sb.ID); err != nil {
				t.Fatal(err)
			}
			a.Svc.Wait()
			check(t, a.Env, a.sb.ID)
		})
	}
}

// Religar o mesmo ambiente não põe nem tira o Docker dele.
func TestReligarMantemODocker(t *testing.T) {
	ctx := context.Background()
	for name, born := range map[string]bool{"com": true, "sem": false} {
		t.Run(name, func(t *testing.T) {
			e := cptest.Setup(t, nil, nil)
			sb := onStack(t, e, born)
			setDocker(t, e, !born)
			for _, step := range []func(context.Context, cp.User, string) (cp.Sandbox, error){e.Svc.Suspend, e.Svc.Resume} {
				if _, err := step(ctx, e.Ana, sb.ID); err != nil {
					t.Fatal(err)
				}
				e.Svc.Wait()
			}
			if e.Prov.Size.Docker != born {
				t.Errorf("ao religar: %+v", e.Prov.Size)
			}
		})
	}
}

// A coluna não pode ficar para trás: um erro ao gravar "sem Docker" impede refazer.
func TestSemGuardarODockerNaoRefaz(t *testing.T) {
	a := setupAccess(t)
	a.suspend(t)
	a.revoke(t)
	a.db.Fail("SetSandboxDocker")
	specs := len(a.Prov.Specs)
	if _, err := a.Svc.Resume(context.Background(), a.Ana, a.sb.ID); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	if sb, _ := a.Store.GetSandbox(context.Background(), a.sb.ID); sb.State == cp.StateRunning || len(a.Prov.Specs) != specs {
		t.Errorf("refez sem guardar: %+v", sb)
	}
}

func TestContaAsSandboxesComDocker(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	admin := e.Ana
	admin.Role = cp.RoleAdmin
	if err := errors.Join(e.Store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}), e.Store.AddMember(ctx, "web", e.Ana.ID, cp.TeamMember)); err != nil {
		t.Fatal(err)
	}
	setDocker(t, e, true)
	for id, sb := range map[string]cp.Sandbox{
		"com":        {Docker: new(true)},
		"do-time":    {Docker: new(true), TeamID: "web", State: cp.StateSuspended},
		"sem":        {Docker: new(false)},
		"antiga":     {},
		"antiga-sem": {Blueprint: "linux-claude"},
		"orfa":       {Blueprint: "apagado"},
		"apagando":   {Docker: new(true), State: cp.StateDeleting},
		"reserva":    {Docker: new(true), Pool: "trg"},
	} {
		sb.ID, sb.OwnerID = "sbx-"+id, e.Ana.ID
		if sb.Blueprint == "" {
			sb.Blueprint = "stack"
		}
		if sb.State == "" {
			sb.State = cp.StateRunning
		}
		if err := e.Store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	for team, want := range map[string]int{"": 3, "web": 1} {
		if got, err := e.Svc.DockerInUse(ctx, admin, team); err != nil || got.Sandboxes != want {
			t.Errorf("%q: %+v %v, esperado %d", team, got, err, want)
		}
	}
	if _, err := e.Svc.DockerInUse(ctx, e.Bia, ""); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("quem não administra: %v", err)
	}
}
