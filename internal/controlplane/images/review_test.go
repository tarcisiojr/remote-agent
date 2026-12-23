package images_test

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
)

// upgrade troca a imagem da plataforma, como uma versão nova dela.
func (e *env) upgrade(t *testing.T, image string) {
	t.Helper()
	cfg := cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, Network: "sbx-net", SandboxImage: image, MaxPerUser: 2}
	e.Build(cfg, e.db, e.prov, nil, nil)
	e.Images.UseClock(func() time.Time { return e.now })
}

func (e *env) maintain(t *testing.T) {
	t.Helper()
	if err := e.Images.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Um blueprint salvo de uma sandbox sem imagem própria acompanha a imagem da
// plataforma, e o que a cita pelo nome continua valendo com a anterior.
func TestTrocarAImagemDaPlataformaNaoBloqueia(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	e.maintain(t)
	sb := cptest.RunningSandbox(t, e.Env)
	saved, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, blueprints.SaveRequest{Name: "API pronta"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Blueprints.Update(ctx, e.Admin, bp, blueprints.UpdateRequest{Devcontainer: `{"name":"Dev","image":"img:dev"}`}); err != nil {
		t.Fatal(err)
	}
	copied, err := e.Blueprints.Duplicate(ctx, e.Admin, bp)
	if err != nil {
		t.Fatal(err)
	}
	e.upgrade(t, "img:nova")
	for id, want := range map[string]string{saved.ID: "img:nova", bp: "img:dev", copied.ID: "img:dev"} {
		if id == saved.ID {
			err = e.createAs(t, e.Ana, id)
		} else {
			err = e.create(t, id)
		}
		if err != nil || e.usedImage() != want {
			t.Errorf("%s: %s %v", id, e.usedImage(), err)
		}
	}
}

// O blueprint gravado antes das assinaturas guarda o nome da imagem da plataforma.
func TestBlueprintAntigoSobreviveATrocaDaImagemDaPlataforma(t *testing.T) {
	for name, leaked := range map[string]*bool{"adotado": nil, "depois de trocar a chave": new(false), "depois de um vazamento": new(true)} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			old := cp.Blueprint{ID: "snap-antigo", Name: "Antigo", Image: "img:dev", Source: cp.BlueprintSnapshot, CreatedBy: e.Admin.ID, Proof: cp.ImageProof{Adoptable: true}}
			if err := e.Store.CreateBlueprint(t.Context(), old); err != nil {
				t.Fatal(err)
			}
			e.db.Fail("SetBlueprintProof")
			if err := e.Images.Maintain(t.Context()); err == nil {
				t.Fatal("a adoção não pode terminar sem ele")
			}
			e.db.Fail()
			e.maintain(t)
			if leaked != nil {
				got, err := e.Images.Rotate(t.Context(), e.Admin, *leaked)
				if err != nil || got.Refused != 0 {
					t.Fatalf("%+v %v", got, err)
				}
				e.now = e.now.AddDate(0, 0, 2) // a anterior deixou de valer
				e.maintain(t)
			}
			e.upgrade(t, "img:nova")
			if err := e.create(t, old.ID); err != nil || e.usedImage() != "img:dev" {
				t.Fatalf("%s %v", e.usedImage(), err)
			}
		})
	}
}

// Sem refazer os passos, os mesmos arquivos dariam a mesma imagem.
func TestConstruirDeNovoNaoUsaOCache(t *testing.T) {
	e, own := scanned(t)
	var cached []bool
	e.prov.Build = func(req provider.BuildRequest, _ io.Writer) error {
		cached = append(cached, !req.NoCache)
		return nil
	}
	save := func(dockerfile string) {
		t.Helper()
		_, _, err := e.Blueprints.Update(t.Context(), e.Admin, bp, blueprints.UpdateRequest{Devcontainer: file, Dockerfile: dockerfile, BaseVersion: e.detail(t, bp).LatestVersion})
		if err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
	}
	save("FROM img:dev\nRUN true")
	save("FROM img:dev\nRUN true")
	save("FROM img:dev\nRUN false")
	*own = []provider.Vulnerability{unfixed}
	save("FROM img:dev\nRUN sem-correcao")
	*own = []provider.Vulnerability{critical} // impedida: a em vigor é a anterior
	save("FROM img:dev\nRUN com-correcao")
	*own = nil
	save("FROM img:dev\nRUN outra")
	save("FROM img:dev\nRUN mais-outra")
	if want := []bool{true, false, true, true, true, false, true}; !slices.Equal(cached, want) {
		t.Fatalf("com cache: %v, e não %v", cached, want)
	}
	e.db.Fail("ImageScans")
	if _, _, err := e.Blueprints.Update(t.Context(), e.Admin, bp, blueprints.UpdateRequest{Devcontainer: file, Dockerfile: "FROM img:dev", BaseVersion: 7}); err == nil {
		t.Fatal("sem saber das falhas, não constrói")
	}
}

// Uma imagem que entrou em uso sem ser verificada ganha o prazo e o aviso quando a
// verificação acha uma falha; a que ainda não vale, não.
func TestVerificadaDepoisDeEmUsoDaOPrazo(t *testing.T) {
	e, own := scanned(t)
	notes := &notifier{}
	e.Svc.UseNotifier(notes, "")
	copied, err := e.Blueprints.Duplicate(t.Context(), e.Admin, bp)
	if err != nil {
		t.Fatal(err)
	}
	seen := e.prov.DBAt
	e.prov.DBAt = func() (time.Time, error) { return time.Time{}, provider.ErrNoScanDB }
	*own = []provider.Vulnerability{critical}
	if v := e.build(t, copied.ID); v.Status != cp.VersionReady {
		t.Fatalf("sem base, só avisa: %+v", v)
	}
	e.prov.DBAt = seen
	e.now = e.now.AddDate(0, 0, 1)
	e.routines(t)
	if err := e.create(t, copied.ID); err != nil {
		t.Fatalf("recusada na hora: %v", err)
	}
	if d := e.detail(t, copied.ID); d.Check.BlocksAt == nil || !d.Check.BlocksAt.Equal(e.now.AddDate(0, 0, 7)) {
		t.Fatalf("sem data: %+v", d.Check)
	}
	e.Svc.Wait()
	if got := notes.texts(); len(got) != 1 || len(e.audited(t, "image.new_flaw")) != 1 {
		t.Fatalf("avisos: %v", got)
	}
	e.now = e.now.AddDate(0, 0, 7)
	e.refused(t, copied.ID, cp.ImageBlocked)
	if v := e.build(t, copied.ID); v.Status != cp.VersionBlocked {
		t.Fatalf("a versão nova não tem prazo: %+v", v)
	}
}

// installed cadastra e homologa um agente com imagem própria.
func (e *env) installed(t *testing.T) cp.Agent {
	t.Helper()
	ctx := t.Context()
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, cp.Agent{ID: "acme", Name: "Acme", Args: []string{"acme"}, Prompt: cp.PromptArgument, Install: "RUN true"}, true); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "acme"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	list, err := e.Store.CustomAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return list[0]
}

func (e *env) createAs(t *testing.T, user cp.User, id string) error {
	t.Helper()
	sb, err := e.Svc.CreateSandbox(t.Context(), user, cp.CreateSandboxRequest{Blueprint: id})
	if err == nil {
		cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
	}
	return err
}

func mounts(s provider.Spec) bool {
	return slices.ContainsFunc(s.Agents, func(a provider.AgentImage) bool { return a.ID == "acme" })
}

// O agente impedido avisa quem administra, fica fora das sandboxes novas e só recusa a
// que nasceria para ele.
func TestAgenteImpedidoFicaDeFora(t *testing.T) {
	e, own := scanned(t)
	notes := &notifier{}
	e.Svc.UseNotifier(notes, "")
	e.installed(t)
	e.now = e.now.AddDate(0, 0, 8)
	*own = []provider.Vulnerability{critical}
	e.routines(t)
	e.Svc.Wait()
	day := e.now.AddDate(0, 0, 7).Format("02/01/2006")
	if got := notes.texts(); len(got) != 1 || !strings.Contains(got[0], "acme") || !strings.Contains(got[0], day) {
		t.Fatalf("quem administra é avisado com a data: %v", got)
	}
	last := func() provider.Spec { return e.Prov.Specs[len(e.Prov.Specs)-1] }
	if err := e.create(t, bp); err != nil || !mounts(last()) {
		t.Fatalf("na semana, ele ainda entra: %v", err)
	}
	e.now = e.now.AddDate(0, 0, 7)
	if err := e.create(t, bp); err != nil {
		t.Fatalf("um agente impedido não para os outros: %v", err)
	}
	if got := last(); mounts(got) || strings.Contains(got.Env["AGENTD_AGENTS"], "acme") {
		t.Fatalf("ele não pode entrar: %+v %s", got.Agents, got.Env["AGENTD_AGENTS"])
	}
	agents, err := e.Svc.Agents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.Svc.BlockedAgents(t.Context(), agents); err != nil || len(got) != 1 || !strings.Contains(got["acme"], critical.ID) {
		t.Fatalf("motivo: %v %v", got, err)
	}
	var refusal *cp.ImageError
	if _, err := e.Svc.CreateSandbox(t.Context(), e.Admin, cp.CreateSandboxRequest{Blueprint: bp, Auto: true, Agent: "acme"}); !errors.As(err, &refusal) || refusal.Code != cp.ImageBlocked {
		t.Fatalf("a tarefa é do agente impedido: %v", err)
	}
	if err := e.Svc.CheckTeamBlueprint(t.Context(), "", bp, "acme"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("a reserva dele: %v", err)
	}
	if err := e.Svc.CheckTeamBlueprint(t.Context(), "", bp, "sumiu"); err != nil {
		t.Fatalf("quem diz que ele não está homologado é a sessão: %v", err)
	}
}

// O agente é conferido antes de parar a sandbox atual, e a recusa é auditada uma vez.
func TestAgenteConferidoAntesDaTroca(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	e.maintain(t)
	a := e.installed(t)
	copied, err := e.Blueprints.Duplicate(ctx, e.Admin, bp)
	if err != nil {
		t.Fatal(err)
	}
	sb, err := e.Svc.CreateSandbox(ctx, e.Admin, cp.CreateSandboxRequest{Blueprint: bp})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
	bad := a.Proof
	bad.Digest = cptest.DigestOf("outra")
	if err := e.Store.SetAgentProof(ctx, a.ID, a.Image, bad); err != nil {
		t.Fatal(err)
	}
	var refusal *cp.ImageError
	if _, err := e.Svc.MoveSandbox(ctx, e.Admin, sb.ID, copied.ID, false, nil); !errors.As(err, &refusal) || refusal.Code != cp.ImageSignature {
		t.Fatalf("troca: %v", err)
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
	for range 3 {
		if err := e.Svc.CheckTeamBlueprint(ctx, "", bp, ""); !errors.Is(err, cp.ErrInvalidInput) {
			t.Fatalf("a reserva seria criada e apagada a cada volta: %v", err)
		}
	}
	if got := e.audited(t, "image.signature_failed"); len(got) != 1 {
		t.Fatalf("auditoria: %v", got)
	}
	// Consertada e quebrada de novo, é outra recusa.
	for _, p := range []cp.ImageProof{a.Proof, bad} {
		if err := e.Store.SetAgentProof(ctx, a.ID, a.Image, p); err != nil {
			t.Fatal(err)
		}
		_ = e.Svc.CheckTeamBlueprint(ctx, "", bp, "")
	}
	if got := e.audited(t, "image.signature_failed"); len(got) != 2 {
		t.Fatalf("auditoria: %v", got)
	}
}

// Refazer o ambiente não é impedido pelas falhas, nem do blueprint nem do agente. Com a
// assinatura errada, a sandbox continua suspensa, e consertada, volta.
func TestRefazerOAmbienteSoExigeAAssinatura(t *testing.T) {
	e, own := scanned(t)
	ctx := t.Context()
	e.maintain(t)
	agent := e.installed(t)
	v := e.build(t, bp)
	sb, err := e.Svc.CreateSandbox(ctx, e.Admin, cp.CreateSandboxRequest{Blueprint: bp})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
	*own = []provider.Vulnerability{critical}
	e.now = e.now.AddDate(0, 0, 8)
	e.routines(t)
	e.now = e.now.AddDate(0, 0, 8)
	e.refused(t, bp, cp.ImageBlocked)

	// lose suspende a sandbox, tira o ambiente dela e pede para retomar.
	lose := func(want cp.SandboxState) cp.Sandbox {
		t.Helper()
		now := cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
		if _, err := e.Svc.Suspend(ctx, e.Admin, sb.ID); err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, e.Env, sb.ID, cp.StateSuspended)
		e.Prov.Remove(now.ProviderRef)
		if _, err := e.Svc.Resume(ctx, e.Admin, sb.ID); err != nil {
			t.Fatal(err)
		}
		return cptest.WaitState(t, e.Env, sb.ID, want)
	}
	lose(cp.StateRunning)
	if spec := e.Prov.Specs[len(e.Prov.Specs)-1]; !mounts(spec) || !strings.Contains(spec.Image, v.Proof.Digest) {
		t.Fatalf("o ambiente volta com o que tinha: %+v", spec)
	}

	bad := func(p cp.ImageProof) cp.ImageProof { p.Digest = cptest.DigestOf("outra"); return p }
	for name, set := range map[string]func(fixed bool) error{
		"blueprint": func(fixed bool) error {
			p := v.Proof
			if !fixed {
				p = bad(p)
			}
			return e.Store.SetBlueprintProof(ctx, bp, v.Version, p)
		},
		"agente": func(fixed bool) error {
			p := agent.Proof
			if !fixed {
				p = bad(p)
			}
			return e.Store.SetAgentProof(ctx, agent.ID, agent.Image, p)
		},
	} {
		if err := set(false); err != nil {
			t.Fatal(err)
		}
		if got := lose(cp.StateSuspended); !strings.Contains(got.LastError, "assinatura da imagem") {
			t.Errorf("%s: sem o motivo: %q", name, got.LastError)
		}
		if err := set(true); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Svc.Resume(ctx, e.Admin, sb.ID); err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
	}
}

// A imagem da plataforma sem pacotes, como a de um agente que é um executável só, segue
// o prazo de todas: nem a base nova a repete.
func TestImagemDaPlataformaSemPacotesNaoSeRepete(t *testing.T) {
	e, _ := scanned(t)
	e.prov.Scan = func(string) ([]provider.Vulnerability, error) { return nil, provider.ErrScanNothing }
	want := func(n int, when string) {
		t.Helper()
		e.routines(t)
		if got := e.scans("img:dev@"); got != n {
			t.Fatalf("%s: %d verificações, e não %d", when, got, n)
		}
	}
	want(1, "a primeira")
	for range 3 {
		e.now = e.now.Add(time.Minute)
		want(1, "a cada rodada")
	}
	e.now = e.now.AddDate(0, 0, 1) // com ela, a base também anda um dia
	want(1, "com a base nova")
	e.prov.Push("img:dev", cptest.DigestOf("outra base"))
	want(2, "com outro conteúdo")
	if err := e.Store.RequestImageScan(t.Context(), cptest.DigestOf("outra base"), e.now); err != nil {
		t.Fatal(err)
	}
	want(3, "a pedido")
	e.now = e.now.AddDate(0, 0, 7)
	want(4, "uma semana depois")
}
