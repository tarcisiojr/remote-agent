package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// webEditors é o uso dos editores, por sandbox, e o que foi pedido a eles.
type webEditors struct {
	use     map[string]cp.WebEditorActivity
	stopped []string
	err     error
}

func (w *webEditors) Activity(id string) cp.WebEditorActivity { return w.use[id] }

func (w *webEditors) Stop(_ context.Context, id, why string) error {
	w.stopped = append(w.stopped, id+"|"+why)
	return w.err
}

// withWebEditor é uma instalação que oferece o editor, com ele permitido pela organização.
func withWebEditor(t *testing.T, live cp.LiveSource, saved cp.UserSecrets, change func(*cp.Config)) (cptest.Env, *webEditors) {
	t.Helper()
	e := cptest.Setup(t, live, saved)
	cfg := cptest.Config()
	cfg.Preview, cfg.WebEditorImage = true, "remote-agents/web-editor:1"
	if change != nil {
		change(&cfg)
	}
	e.Build(cfg, e.Store, e.Prov, live, saved)
	open := &webEditors{use: map[string]cp.WebEditorActivity{}}
	e.Svc.UseWebEditors(open)
	webEditorRules(t, e, cp.SandboxRules{WebEditor: new(true)})
	return e, open
}

func webEditorRules(t *testing.T, e cptest.Env, rules cp.SandboxRules) {
	t.Helper()
	org, err := e.Store.Organization(context.Background())
	org.Policy.Sandbox = rules
	if err := errors.Join(err, e.Store.SetOrganization(context.Background(), org)); err != nil {
		t.Fatal(err)
	}
}

func TestEditorNoNavegadorSoComARegraLigada(t *testing.T) {
	ctx := context.Background()
	e, _ := withWebEditor(t, nil, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	if terms, err := e.Svc.CheckWebEditor(ctx, e.Ana.ID, sb.ID); err != nil || terms.Lasts != 8*time.Hour {
		t.Fatalf("%v %v", terms, err)
	}
	for name, id := range map[string]string{"outra pessoa": e.Bia.ID, "quem administra": e.Admin.ID, "ninguém": "nao"} {
		if _, err := e.Svc.CheckWebEditor(ctx, id, sb.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A do editor da máquina não abre a do navegador.
	webEditorRules(t, e, cp.SandboxRules{Editor: new(true)})
	var off *cp.WebEditorOffError
	if _, err := e.Svc.CheckWebEditor(ctx, e.Ana.ID, sb.ID); !errors.As(err, &off) || !errors.Is(err, cp.ErrForbidden) || off.Error() != "a plataforma não deixa abrir o editor no navegador" {
		t.Errorf("vem desligado: %v", err)
	}
	webEditorRules(t, e, cp.SandboxRules{WebEditor: new(true)})
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if _, err := e.Svc.CheckWebEditor(ctx, e.Ana.ID, sb.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("suspensa: %v", err)
	}
}

func TestInstalacaoSemOEditorNoNavegador(t *testing.T) {
	for missing, change := range map[string]func(*cp.Config){
		cp.WebEditorNeedsDomain: func(c *cp.Config) { c.Preview = false },
		cp.WebEditorNeedsImage:  func(c *cp.Config) { c.WebEditorImage = "" },
	} {
		e, _ := withWebEditor(t, nil, nil, change)
		sb := cptest.RunningSandbox(t, e)
		if _, err := e.Svc.CheckWebEditor(context.Background(), e.Ana.ID, sb.ID); !errors.Is(err, cp.ErrNoWebEditor) || e.Svc.WebEditorMissing() != missing {
			t.Errorf("%s: %v, falta %q", missing, err, e.Svc.WebEditorMissing())
		}
	}
}

func TestTimeSoFechaOEditorNoNavegador(t *testing.T) {
	long, short := int64(cp.MaxWebEditorSeconds), int64(cp.MinWebEditorSeconds)
	big, small := int64(cp.MaxWebEditorMemoryMB), int64(cp.MinWebEditorMemoryMB)
	p := cp.EffectiveSandbox(cp.SandboxRules{WebEditorSeconds: &short, WebEditorMemoryMB: &small}, &cp.SandboxRules{WebEditor: new(true), WebEditorSeconds: &long, WebEditorMemoryMB: &big})
	if p.WebEditor.Value || p.WebEditorSeconds.Value != short || p.WebEditorMemoryMB.Value != small {
		t.Errorf("o time não abre o que a organização fechou: %+v", p)
	}
	p = cp.EffectiveSandbox(cp.SandboxRules{WebEditor: new(true)}, &cp.SandboxRules{WebEditor: new(false), WebEditorSeconds: &short, WebEditorMemoryMB: &small})
	if p.WebEditor != (cp.Toggle{Value: false, Origin: cp.FromTeam}) || p.WebEditorSeconds.Value != short || p.WebEditorMemoryMB.Value != small {
		t.Errorf("o time fecha, encurta e reduz: %+v", p)
	}
	for _, r := range []cp.SandboxRules{
		{WebEditorSeconds: new(short - 1)}, {WebEditorSeconds: new(long + 1)}, {WebEditorMemoryMB: new(small - 1)}, {WebEditorMemoryMB: new(big + 1)},
	} {
		if err := r.Check(); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("fora dos limites: %v", err)
		}
	}
	if err := (cp.SandboxRules{WebEditorSeconds: &long, WebEditorMemoryMB: &big}).Check(); err != nil {
		t.Error(err)
	}
}

// O ambiente do editor é de código que ninguém conferiu: só vai para ele o que o plano diz.
func TestAmbienteDoEditorNaoTemSegredo(t *testing.T) {
	ctx := context.Background()
	e, _ := withWebEditor(t, nil, cptest.Secrets{Vars: map[string]string{"NPM_TOKEN": "segredo-da-ana"}, GitLab: &cptest.Credential{BaseURL: "https://gitlab.example.com", Token: "segredo-do-git"}}, nil)
	sb := cptest.RunningSandboxOn(t, e, e.Ana, "https://gitlab.example.com/acme/api.git")
	webEditorRules(t, e, cp.SandboxRules{WebEditor: new(true), WebEditorMemoryMB: new(int64(3072)), WebEditorSeconds: new(int64(3600))})
	spec, err := e.Svc.WebEditorSpec(ctx, e.Ana.ID, sb.ID, "wed-1")
	if err != nil {
		t.Fatal(err)
	}
	if spec.ID != "wed-1" || spec.SandboxID != sb.ID || spec.WorkspaceVolume != cp.WorkspaceVolume(sb.ID) || spec.MemoryMB != 3072 || spec.CPUs != 2 || spec.Lasts != time.Hour {
		t.Errorf("%+v", spec)
	}
	allowed := []string{
		"AGENTD_RELAY_URL", "AGENTD_RELAY_CA", "AGENTD_SANDBOX_ID", "AGENTD_WORKDIR", "AGENTD_GIT_NAME", "AGENTD_GIT_EMAIL", "AGENTD_EDITOR_SECONDS",
		"AGENTD_GIT_HOST", "AGENTD_REPO_URL",
		"GOPROXY", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
	}
	for name, value := range spec.Env {
		if !slices.Contains(allowed, name) || strings.Contains(value, "segredo") {
			t.Errorf("não devia ir para o editor: %s=%s", name, value)
		}
	}
	if spec.Env["AGENTD_SANDBOX_ID"] != "wed-1" || spec.Env["AGENTD_GIT_EMAIL"] != e.Ana.Email || spec.Env["AGENTD_EDITOR_SECONDS"] != "3600" ||
		spec.Env["AGENTD_GIT_HOST"] != "gitlab.example.com" || spec.Env["AGENTD_REPO_URL"] != sb.RepoURL {
		t.Errorf("%v", spec.Env)
	}
	// Sem repositório, ou sem conta que o alcance, não há git a oferecer.
	for _, repo := range []string{"", "https://github.com/acme/api.git"} {
		e.Svc.Wait()
		if err := e.Store.DeleteSandbox(ctx, sb.ID); err != nil {
			t.Fatal(err)
		}
		other := cptest.RunningSandboxOn(t, e, e.Ana, repo)
		sb = other
		spec, err := e.Svc.WebEditorSpec(ctx, e.Ana.ID, other.ID, "wed-2")
		if err != nil || spec.Env["AGENTD_GIT_HOST"]+spec.Env["AGENTD_REPO_URL"] != "" {
			t.Errorf("%q: %v %v", repo, spec.Env, err)
		}
	}
}

func TestEditorNoNavegadorSemOBanco(t *testing.T) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, nil)
	cfg := cptest.Config()
	cfg.Preview, cfg.WebEditorImage = true, "img"
	a.Build(cfg, db, a.Prov, nil, nil)
	webEditorRules(t, a.Env, cp.SandboxRules{WebEditor: new(true)})
	sb := cptest.RunningSandbox(t, a.Env)
	for _, op := range []string{"GetUser", "GetSandbox", "Organization"} {
		db.Fail(op)
		if _, err := a.Svc.WebEditorSpec(ctx, a.Ana.ID, sb.ID, "wed-1"); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", op, err)
		}
	}
	db.Fail("ListSandboxes")
	if _, err := a.Svc.WebEditorsInUse(ctx, a.Admin, ""); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("contar: %v", err)
	}
	if err := a.Svc.ReserveWebEditor(ctx, "sbx-nenhuma", 0, 0); err != nil {
		t.Errorf("a sandbox apagada não reserva nada: %v", err)
	}
	db.Fail("SetWebEditorResources")
	if err := a.Svc.ReserveWebEditor(ctx, sb.ID, 0, 0); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("quem devolve a reserva precisa saber: %v", err)
	}
}

func TestSuspenderEApagarLevamOEditor(t *testing.T) {
	ctx := context.Background()
	e, open := withWebEditor(t, nil, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	open.err = errors.New("não saiu")
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended) // a faxina insiste com o editor
	if err := e.Svc.Delete(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if got, err := e.Store.GetSandbox(ctx, sb.ID); err != nil || !strings.Contains(got.LastError, "encerrando o editor no navegador") {
		t.Errorf("com o editor preso ao volume, a exclusão não termina: %+v %v", got, err)
	}
	open.err = nil
	if err := e.Svc.Delete(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if _, err := e.Store.GetSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("não foi apagada: %v", err)
	}
	want := []string{sb.ID + "|a sandbox foi suspensa", sb.ID + "|a sandbox foi apagada", sb.ID + "|a sandbox foi apagada"}
	if !slices.Equal(open.stopped, want) {
		t.Errorf("%q", open.stopped)
	}
}

func TestEditorNoNavegadorContaComoUso(t *testing.T) {
	c := &clock{at: time.Now().Add(3 * time.Hour)}
	for name, tt := range map[string]struct {
		seen time.Duration // há quanto tempo alguém o usou
		use  cp.WebEditorActivity
		rule bool
		want cp.SandboxState
	}{
		"em uso":               {10 * time.Second, cp.WebEditorActivity{Open: true}, true, cp.StateRunning},
		"aberto e parado":      {30 * time.Minute, cp.WebEditorActivity{Open: true}, true, cp.StateRunning},
		"encerrado agora":      {10 * time.Second, cp.WebEditorActivity{}, true, cp.StateRunning},
		"encerrado pela regra": {10 * time.Second, cp.WebEditorActivity{}, false, cp.StateRunning},
		"encerrado há tempo":   {2 * time.Hour, cp.WebEditorActivity{}, true, cp.StateSuspended},
		"a plataforma subiu":   {30 * time.Minute, cp.WebEditorActivity{Guessed: true}, true, cp.StateRunning},
		"subiu, sem a regra":   {30 * time.Minute, cp.WebEditorActivity{Guessed: true}, false, cp.StateSuspended},
	} {
		t.Run(name, func(t *testing.T) {
			live := &cptest.Live{}
			e, open := withWebEditor(t, live, nil, nil)
			e.Svc.UseClock(c.now)
			sb := cptest.RunningSandbox(t, e)
			live.Connected = []cp.LiveSandbox{{ID: sb.ID}}
			webEditorRules(t, e, cp.SandboxRules{WebEditor: &tt.rule})
			tt.use.SeenAt = c.now().Add(-tt.seen)
			open.use[sb.ID] = tt.use
			if _, err := suspendIdle(t, e, time.Hour); err != nil {
				t.Fatal(err)
			}
			cptest.WaitState(t, e, sb.ID, tt.want)
			view, err := e.Svc.View(context.Background(), e.Ana, sb.ID)
			if using := view.Lifecycle.Awake == cp.AwakeEditor; err != nil || using != (name == "em uso") {
				t.Errorf("%+v %v", view.Lifecycle, err)
			}
		})
	}
}

func TestQuantosEditoresNoNavegadorEstaoAbertos(t *testing.T) {
	ctx := context.Background()
	e, open := withWebEditor(t, nil, nil, nil)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	for id, team := range map[string]string{"sbx-1": "web", "sbx-2": "", "sbx-3": "web"} {
		if err := e.Store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: e.Ana.ID, TeamID: team, Blueprint: "linux-claude", State: cp.StateRunning}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	open.use["sbx-1"], open.use["sbx-2"] = cp.WebEditorActivity{Open: true}, cp.WebEditorActivity{Open: true}
	open.use["sbx-3"] = cp.WebEditorActivity{SeenAt: time.Now()} // já encerrado
	for team, want := range map[string]int{"": 2, "web": 1} {
		if got, err := e.Svc.WebEditorsInUse(ctx, e.Admin, team); err != nil || got.Editors != want {
			t.Errorf("%q: %+v %v", team, got, err)
		}
	}
	if _, err := e.Svc.WebEditorsInUse(ctx, e.Ana, ""); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("só quem administra: %v", err)
	}
}
